// Package openfga prepares isolated relationship projections for catalog versions.
// The catalog owns the source data and active pointer; this package only writes
// and verifies an OpenFGA store that can later be associated with one version.
package openfga

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"approvalrouter/internal/jsoncheck"
	"approvalrouter/internal/operation"
)

var (
	ErrInvalidProjection  = errors.New("invalid OpenFGA projection")
	ErrProjectionMismatch = errors.New("OpenFGA readback differs from catalog projection")
	ErrInvalidResponse    = errors.New("invalid OpenFGA response or request configuration")
	ErrUnavailable        = errors.New("OpenFGA temporarily unavailable")
)

type Tuple struct {
	User     string `json:"user"`
	Relation string `json:"relation"`
	Object   string `json:"object"`
}

type Projection struct {
	Name   string
	Model  json.RawMessage
	Tuples []Tuple
}

type Prepared struct {
	StoreID            string
	ModelID            string
	RelationshipSHA256 string
	RelationshipCount  int
}

type Client struct {
	BaseURL string
	Token   string
	HTTP    *http.Client
	Limit   *operation.Limit
	Metrics *operation.Metrics
}

// DigestTuples gives the same digest regardless of tuple order. Duplicate
// tuples are rejected so an expected count cannot hide duplicate source data.
func DigestTuples(tuples []Tuple) (string, int, error) {
	ordered := append([]Tuple{}, tuples...)
	for _, tuple := range ordered {
		if tuple.User == "" || tuple.Relation == "" || tuple.Object == "" {
			return "", 0, ErrInvalidProjection
		}
	}
	sort.Slice(ordered, func(i, j int) bool {
		if ordered[i].Object != ordered[j].Object {
			return ordered[i].Object < ordered[j].Object
		}
		if ordered[i].Relation != ordered[j].Relation {
			return ordered[i].Relation < ordered[j].Relation
		}
		return ordered[i].User < ordered[j].User
	})
	for i := 1; i < len(ordered); i++ {
		if ordered[i] == ordered[i-1] {
			return "", 0, fmt.Errorf("duplicate tuple %+v: %w", ordered[i], ErrInvalidProjection)
		}
	}
	encoded, err := json.Marshal(ordered)
	if err != nil {
		return "", 0, err
	}
	hash := sha256.Sum256(encoded)
	return hex.EncodeToString(hash[:]), len(ordered), nil
}

// DigestModel hashes the JSON meaning of an authorization model, independent
// of object-key order and whitespace. The server-generated ID is not part of
// the model definition.
func DigestModel(model []byte) (string, error) {
	if err := jsoncheck.UniqueObjectKeys(model); err != nil {
		return "", fmt.Errorf("invalid authorization model: %w", err)
	}
	var value map[string]any
	if err := json.Unmarshal(model, &value); err != nil || value == nil {
		return "", ErrInvalidProjection
	}
	if _, hasID := value["id"]; hasID {
		return "", ErrInvalidProjection
	}
	canonical, err := json.Marshal(normalizeModelDefaults(value))
	if err != nil {
		return "", err
	}
	hash := sha256.Sum256(canonical)
	return hex.EncodeToString(hash[:]), nil
}

// OpenFGA expands omitted protobuf defaults when a model is read back.
// Drop only fields whose empty values are known to be equivalent to omission;
// relation rewrites such as {"this":{}} must remain in the digest.
func normalizeModelDefaults(value any) any {
	switch object := value.(type) {
	case map[string]any:
		for key, child := range object {
			switch key {
			case "conditions", "relations":
				if entries, ok := child.(map[string]any); ok && len(entries) == 0 {
					delete(object, key)
					continue
				}
			case "metadata", "source_info":
				if child == nil {
					delete(object, key)
					continue
				}
			case "condition", "module":
				if child == "" {
					delete(object, key)
					continue
				}
			}
			object[key] = normalizeModelDefaults(child)
		}
	case []any:
		for i, child := range object {
			object[i] = normalizeModelDefaults(child)
		}
	}
	return value
}

// Prepare creates a new store, writes the model and tuples, then reads all
// tuples back including every page. A failed preparation may leave an orphan
// store, but it never receives an active catalog pointer.
func (c Client) Prepare(ctx context.Context, projection Projection) (Prepared, error) {
	if projection.Name == "" || !json.Valid(projection.Model) || len(bytes.TrimSpace(projection.Model)) == 0 || bytes.TrimSpace(projection.Model)[0] != '{' {
		return Prepared{}, ErrInvalidProjection
	}
	expectedHash, expectedCount, err := DigestTuples(projection.Tuples)
	if err != nil {
		return Prepared{}, err
	}
	var store struct {
		ID string `json:"id"`
	}
	if err := c.post(ctx, "/stores", map[string]string{"name": projection.Name}, &store); err != nil {
		return Prepared{}, err
	}
	prepared := Prepared{StoreID: store.ID}
	if store.ID == "" {
		return prepared, errors.New("OpenFGA create store returned no ID")
	}
	root := "/stores/" + url.PathEscape(store.ID)
	var model struct {
		ID string `json:"authorization_model_id"`
	}
	if err := c.post(ctx, root+"/authorization-models", projection.Model, &model); err != nil {
		return prepared, err
	}
	prepared.ModelID = model.ID
	if model.ID == "" {
		return prepared, errors.New("OpenFGA write model returned no ID")
	}
	for offset := 0; offset < len(projection.Tuples); offset += 50 {
		end := min(offset+50, len(projection.Tuples))
		request := map[string]any{
			"authorization_model_id": model.ID,
			"writes":                 map[string]any{"tuple_keys": projection.Tuples[offset:end]},
		}
		if err := c.post(ctx, root+"/write", request, nil); err != nil {
			return prepared, err
		}
	}
	actual, err := c.ReadAll(ctx, store.ID)
	if err != nil {
		return prepared, err
	}
	actualHash, actualCount, err := DigestTuples(actual)
	if err != nil {
		return prepared, err
	}
	if actualCount != expectedCount || actualHash != expectedHash {
		return prepared, fmt.Errorf("expected %d tuples %s, read %d tuples %s: %w",
			expectedCount, expectedHash, actualCount, actualHash, ErrProjectionMismatch)
	}
	prepared.RelationshipSHA256 = actualHash
	prepared.RelationshipCount = actualCount
	return prepared, nil
}

func (c Client) ReadAll(ctx context.Context, storeID string) ([]Tuple, error) {
	return c.readAll(ctx, storeID, 100000)
}

func (c Client) readAll(ctx context.Context, storeID string, maxCount int) ([]Tuple, error) {
	if storeID == "" {
		return nil, ErrInvalidProjection
	}
	path := "/stores/" + url.PathEscape(storeID) + "/read"
	var all []Tuple
	continuation := ""
	seenTokens := map[string]bool{}
	for {
		request := map[string]any{"page_size": 100, "consistency": "HIGHER_CONSISTENCY"}
		if continuation != "" {
			request["continuation_token"] = continuation
		}
		var page struct {
			Tuples []struct {
				Key struct {
					User      string          `json:"user"`
					Relation  string          `json:"relation"`
					Object    string          `json:"object"`
					Condition json.RawMessage `json:"condition"`
				} `json:"key"`
			} `json:"tuples"`
			ContinuationToken string `json:"continuation_token"`
		}
		if err := c.post(ctx, path, request, &page); err != nil {
			return nil, err
		}
		for _, item := range page.Tuples {
			if len(item.Key.Condition) > 0 && string(item.Key.Condition) != "null" {
				var condition struct {
					Name string `json:"name"`
				}
				if err := json.Unmarshal(item.Key.Condition, &condition); err != nil || condition.Name != "" {
					return nil, ErrProjectionMismatch
				}
			}
			if len(all) >= maxCount {
				return nil, fmt.Errorf("OpenFGA tuple count exceeds pinned projection: %w", ErrProjectionMismatch)
			}
			all = append(all, Tuple{User: item.Key.User, Relation: item.Key.Relation, Object: item.Key.Object})
		}
		if page.ContinuationToken == "" {
			return all, nil
		}
		if seenTokens[page.ContinuationToken] {
			return nil, fmt.Errorf("%w: repeated continuation token", ErrInvalidResponse)
		}
		seenTokens[page.ContinuationToken] = true
		continuation = page.ContinuationToken
	}
}

// Verify confirms that the model belongs to this store and hashes every
// relationship read back from the same store. The catalog compares the result
// with the immutable snapshot before marking its version prepared.
func (c Client) Verify(ctx context.Context, storeID, modelID string) (string, int, string, error) {
	return c.verify(ctx, storeID, modelID, 100000)
}
func (c Client) verify(ctx context.Context, storeID, modelID string, maxCount int) (string, int, string, error) {
	if storeID == "" || modelID == "" {
		return "", 0, "", ErrInvalidProjection
	}
	var response struct {
		AuthorizationModel json.RawMessage `json:"authorization_model"`
	}
	path := "/stores/" + url.PathEscape(storeID) + "/authorization-models/" + url.PathEscape(modelID)
	if err := c.get(ctx, path, &response); err != nil {
		return "", 0, "", err
	}
	if err := jsoncheck.UniqueObjectKeys(response.AuthorizationModel); err != nil {
		return "", 0, "", fmt.Errorf("invalid OpenFGA model response: %w", err)
	}
	var model map[string]json.RawMessage
	if err := json.Unmarshal(response.AuthorizationModel, &model); err != nil {
		return "", 0, "", err
	}
	var actualID string
	if err := json.Unmarshal(model["id"], &actualID); err != nil || actualID != modelID {
		return "", 0, "", fmt.Errorf("OpenFGA model %q is absent from store %q: %w", modelID, storeID, ErrProjectionMismatch)
	}
	delete(model, "id")
	modelJSON, err := json.Marshal(model)
	if err != nil {
		return "", 0, "", err
	}
	modelHash, err := DigestModel(modelJSON)
	if err != nil {
		return "", 0, "", err
	}
	tuples, err := c.readAll(ctx, storeID, maxCount)
	if err != nil {
		return "", 0, "", err
	}
	tupleHash, count, err := DigestTuples(tuples)
	return tupleHash, count, modelHash, err
}

func (c Client) get(ctx context.Context, path string, result any) error {
	return c.do(ctx, http.MethodGet, path, nil, result)
}

func (c Client) post(ctx context.Context, path string, payload any, result any) error {
	encoded, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	return c.do(ctx, http.MethodPost, path, encoded, result)
}

func (c Client) do(ctx context.Context, method, path string, encoded []byte, result any) (err error) {
	started := time.Now()
	outcome := "error"
	sent := false
	defer func() {
		if sent {
			c.Metrics.OpenFGA(outcome, started)
		}
	}()
	if c.Limit != nil {
		release, err := c.Limit.Acquire(ctx)
		if err != nil {
			return err
		}
		defer release()
	}
	request, err := http.NewRequestWithContext(ctx, method,
		strings.TrimRight(c.BaseURL, "/")+path, bytes.NewReader(encoded))
	if err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidResponse, err)
	}
	request.Header.Set("Content-Type", "application/json")
	if c.Token != "" {
		request.Header.Set("Authorization", "Bearer "+c.Token)
	}
	httpClient := c.HTTP
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	operation.DependencyCall(ctx)
	sent = true
	response, err := httpClient.Do(request)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, (4<<20)+1))
	if err != nil {
		return err
	}
	if len(body) > 4<<20 {
		return fmt.Errorf("%w: response exceeds 4 MiB", ErrInvalidResponse)
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		if response.StatusCode >= 400 && response.StatusCode < 500 && response.StatusCode != http.StatusTooManyRequests && response.StatusCode != http.StatusRequestTimeout {
			outcome = "client_error"
			return fmt.Errorf("%w: OpenFGA %s: %s", ErrInvalidResponse, response.Status, body)
		}
		outcome = "server_error"
		return fmt.Errorf("%w: OpenFGA %s: %s", ErrUnavailable, response.Status, body)
	}
	if result == nil {
		outcome = "success"
		return nil
	}
	if err := jsoncheck.UniqueObjectKeys(body); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidResponse, err)
	}
	if err := json.Unmarshal(body, result); err != nil {
		return fmt.Errorf("%w: decode response: %v", ErrInvalidResponse, err)
	}
	outcome = "success"
	return nil
}
