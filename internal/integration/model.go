// Package integration accepts catalog changes independently of browser sessions.
// Receiving an operation never mutates the active graph; the worker publishes it.
package integration

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	"approvalrouter/internal/catalog"
	"approvalrouter/internal/jsoncheck"
	"approvalrouter/internal/responsibility"
)

const MaxRequestBytes = 1 << 20
const MaxBatchItems = 100

type Problem struct {
	Type      string `json:"type"`
	Title     string `json:"title"`
	Status    int    `json:"status"`
	Code      string `json:"code"`
	Detail    string `json:"detail"`
	Retryable bool   `json:"retryable"`
	ItemID    string `json:"item_id,omitempty"`
}

func (p *Problem) Error() string { return p.Code + ": " + p.Detail }
func problem(status int, code, detail string) *Problem {
	return &Problem{Type: "urn:catalog-integration:problem:" + strings.ToLower(strings.ReplaceAll(code, "_", "-")), Title: http.StatusText(status), Status: status, Code: code, Detail: detail, Retryable: status >= 500 || status == 429}
}

type Reference struct {
	ID         string `json:"id,omitempty"`
	ExternalID string `json:"external_id,omitempty"`
}
type AttributeDefinition struct {
	ID            string   `json:"id"`
	Name          string   `json:"name"`
	Type          string   `json:"type"`
	AllowedValues []string `json:"allowed_values,omitempty"`
}
type Subject struct {
	Type string `json:"type"`
	ID   string `json:"id"`
}
type Responsible struct {
	RoleID  string  `json:"role_id"`
	Subject Subject `json:"subject"`
}
type Named struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}
type CategoryData struct {
	Name                 string                `json:"name"`
	AccessTypes          []Named               `json:"access_types"`
	AttributeDefinitions []AttributeDefinition `json:"attribute_definitions"`
}
type ResourceData struct {
	Name         string                     `json:"name"`
	Category     Reference                  `json:"category"`
	Parent       *Reference                 `json:"parent"`
	Requestable  bool                       `json:"requestable"`
	Attributes   map[string]json.RawMessage `json:"attributes"`
	Responsibles []Responsible              `json:"responsibles"`
}
type RelationData struct {
	Type string    `json:"type"`
	From Reference `json:"from"`
	To   Reference `json:"to"`
}
type Item struct {
	ItemID           string          `json:"item_id"`
	Kind             string          `json:"kind"`
	Action           string          `json:"action"`
	ExternalID       string          `json:"external_id,omitempty"`
	ID               string          `json:"id,omitempty"`
	ExpectedRevision int64           `json:"expected_revision,omitempty"`
	Data             json.RawMessage `json:"data,omitempty"`
}
type Batch struct {
	ClientRequestID string `json:"client_request_id"`
	Items           []Item `json:"items"`
}
type Entity struct {
	Kind       string `json:"kind"`
	ID         string `json:"id"`
	SourceID   string `json:"source_id"`
	ExternalID string `json:"external_id"`
	Revision   int64  `json:"revision"`
	Deleted    bool   `json:"deleted"`
}
type EntityResult struct {
	ItemID     string `json:"item_id"`
	Kind       string `json:"kind"`
	ID         string `json:"id"`
	ExternalID string `json:"external_id"`
	Revision   int64  `json:"revision"`
	Effect     string `json:"effect"`
}
type Result struct {
	CatalogVersion string         `json:"catalog_version"`
	CheckMode      string         `json:"check_mode"`
	Entities       []EntityResult `json:"entities"`
}
type Operation struct {
	ID             string    `json:"operation_id"`
	SourceID       string    `json:"source_id"`
	Status         string    `json:"status"`
	StatusRevision int64     `json:"status_revision"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
	Result         *Result   `json:"result"`
	Error          *Problem  `json:"error"`
	Request        Batch     `json:"-"`
}
type State struct {
	VersionID string
	Graph     catalog.Graph
	Entities  []Entity
	Authority responsibility.Document
}

func (s State) entity(kind, id string) (Entity, bool) {
	for _, e := range s.Entities {
		if e.Kind == kind && e.ID == id {
			return e, true
		}
	}
	return Entity{}, false
}
func (s State) external(source, kind, external string) (Entity, bool) {
	for _, e := range s.Entities {
		if e.SourceID == source && e.Kind == kind && e.ExternalID == external {
			return e, true
		}
	}
	return Entity{}, false
}
func newID(prefix string) string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return prefix + hex.EncodeToString(b[:])
}
func decode(data []byte, into any) error {
	if err := jsoncheck.UniqueObjectKeys(data); err != nil {
		return err
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err := d.Decode(into); err != nil {
		return err
	}
	var extra any
	if err := d.Decode(&extra); err != io.EOF {
		return fmt.Errorf("trailing JSON")
	}
	return nil
}

var externalPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$`)

func (b Batch) Validate() error {
	if strings.TrimSpace(b.ClientRequestID) == "" || len(b.ClientRequestID) > 128 || len(b.Items) == 0 || len(b.Items) > MaxBatchItems {
		return problem(400, "INVALID_REQUEST", "Нужны client_request_id и от 1 до 100 элементов")
	}
	seen := map[string]bool{}
	targets := map[string]bool{}
	for _, it := range b.Items {
		if it.ItemID == "" || len(it.ItemID) > 128 || seen[it.ItemID] {
			return problem(400, "INVALID_REQUEST", "Некорректный или повторный item_id")
		}
		seen[it.ItemID] = true
		if it.Kind != "resource" && it.Kind != "category" && it.Kind != "relation" {
			return problem(400, "INVALID_REQUEST", "Неизвестный kind")
		}
		if it.Action != "create" && it.Action != "update" && it.Action != "delete" || it.Kind == "category" && it.Action == "delete" || it.Kind == "relation" && it.Action == "update" {
			return problem(400, "INVALID_REQUEST", "Недопустимое действие")
		}
		target := it.Kind + ":" + it.ID
		if it.Action == "create" {
			if !externalPattern.MatchString(it.ExternalID) || it.ID != "" || it.ExpectedRevision != 0 {
				return problem(400, "INVALID_REQUEST", "Создание требует external_id без id/expected_revision")
			}
			target = it.Kind + ":external:" + it.ExternalID
		} else if it.ID == "" || it.ExpectedRevision < 1 || it.ExpectedRevision > catalog.MaxSafeInteger || it.ExternalID != "" {
			return problem(400, "INVALID_REQUEST", "Изменение/удаление требует id и expected_revision")
		}
		if targets[target] {
			return problem(400, "INVALID_REQUEST", "Два действия над одной сущностью")
		}
		targets[target] = true
		if it.Action == "delete" {
			if len(it.Data) != 0 {
				return problem(400, "INVALID_REQUEST", "Удаление не содержит data")
			}
		} else if len(it.Data) == 0 || string(it.Data) == "null" {
			return problem(400, "INVALID_REQUEST", "Не переданы data")
		}
	}
	return nil
}
