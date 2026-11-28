package openfga

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

const testModel = `{"schema_version":"1.1","type_definitions":[{"type":"user"},{"type":"resource","relations":{"owner":{"this":{}}},"metadata":{"relations":{"owner":{"directly_related_user_types":[{"type":"user"}]}}}}]}`

func TestPrepareReadsEveryPageAndDetectsMissingTuples(t *testing.T) {
	tuples := make([]Tuple, 135)
	for i := range tuples {
		tuples[i] = Tuple{Object: "resource:one", Relation: "owner", User: fmt.Sprintf("user:%03d", i)}
	}
	for _, omitLastPage := range []bool{false, true} {
		t.Run(fmt.Sprintf("omit_last_page=%t", omitLastPage), func(t *testing.T) {
			var written []Tuple
			reads := 0
			handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Path {
				case "/stores":
					fmt.Fprint(w, `{"id":"store-1"}`)
				case "/stores/store-1/authorization-models":
					fmt.Fprint(w, `{"authorization_model_id":"model-1"}`)
				case "/stores/store-1/write":
					var request struct {
						Writes struct {
							TupleKeys []Tuple `json:"tuple_keys"`
						} `json:"writes"`
					}
					if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
						t.Errorf("decode write: %v", err)
					}
					written = append(written, request.Writes.TupleKeys...)
					fmt.Fprint(w, `{}`)
				case "/stores/store-1/read":
					reads++
					var request struct {
						ContinuationToken string `json:"continuation_token"`
					}
					if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
						t.Errorf("decode read: %v", err)
					}
					start := 0
					if request.ContinuationToken == "next" {
						start = 100
					}
					end := min(start+100, len(written))
					if omitLastPage && start == 100 {
						end--
					}
					page := struct {
						Tuples []struct {
							Key Tuple `json:"key"`
						} `json:"tuples"`
						ContinuationToken string `json:"continuation_token,omitempty"`
					}{}
					for _, tuple := range written[start:end] {
						page.Tuples = append(page.Tuples, struct {
							Key Tuple `json:"key"`
						}{Key: tuple})
					}
					if start == 0 {
						page.ContinuationToken = "next"
					}
					if err := json.NewEncoder(w).Encode(page); err != nil {
						t.Errorf("write page: %v", err)
					}
				default:
					t.Errorf("unexpected path %s", r.URL.Path)
					http.NotFound(w, r)
				}
			})
			client := &http.Client{Transport: handlerTransport{handler}}
			prepared, err := (Client{BaseURL: "http://openfga.test", HTTP: client}).Prepare(context.Background(), Projection{
				Name: "draft-v1", Model: json.RawMessage(testModel), Tuples: tuples,
			})
			if reads != 2 || len(written) != len(tuples) {
				t.Fatalf("reads=%d writes=%d", reads, len(written))
			}
			if omitLastPage {
				if !errors.Is(err, ErrProjectionMismatch) || prepared.RelationshipSHA256 != "" {
					t.Fatalf("incomplete projection: %+v, %v", prepared, err)
				}
			} else if err != nil || prepared.RelationshipCount != 135 || prepared.StoreID != "store-1" || prepared.ModelID != "model-1" {
				t.Fatalf("complete projection: %+v, %v", prepared, err)
			}
		})
	}
}

type handlerTransport struct{ handler http.Handler }

func (transport handlerTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	recorder := httptest.NewRecorder()
	transport.handler.ServeHTTP(recorder, request)
	return recorder.Result(), nil
}

func TestDigestTuplesRejectsDuplicates(t *testing.T) {
	tuple := Tuple{User: "user:1", Relation: "owner", Object: "resource:one"}
	if _, _, err := DigestTuples([]Tuple{tuple, tuple}); !errors.Is(err, ErrInvalidProjection) {
		t.Fatalf("duplicate tuple: %v", err)
	}
}

func TestDigestModelMatchesOpenFGADefaults(t *testing.T) {
	expected, err := DigestModel([]byte(testModel))
	if err != nil {
		t.Fatal(err)
	}
	readback := `{"schema_version":"1.1","type_definitions":[{"type":"user","relations":{},"metadata":null},{"type":"resource","relations":{"owner":{"this":{}}},"metadata":{"relations":{"owner":{"directly_related_user_types":[{"type":"user","condition":""}],"module":"","source_info":null}},"module":"","source_info":null}}],"conditions":{}}`
	actual, err := DigestModel([]byte(readback))
	if err != nil || actual != expected {
		t.Fatalf("readback model differs: expected=%s actual=%s err=%v", expected, actual, err)
	}
}

func TestVerifyRequiresModelInSameStoreAndReadsTuples(t *testing.T) {
	tuple := Tuple{User: "user:anna", Relation: "owner", Object: "resource:one"}
	for _, modelID := range []string{"model-1", "other-model"} {
		t.Run(modelID, func(t *testing.T) {
			reads := 0
			handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Path {
				case "/stores/store-1/authorization-models/model-1":
					fmt.Fprintf(w, `{"authorization_model":{"id":%q,"schema_version":"1.1","type_definitions":[]}}`, modelID)
				case "/stores/store-1/read":
					reads++
					json.NewEncoder(w).Encode(map[string]any{"tuples": []any{map[string]any{"key": tuple}}})
				default:
					http.NotFound(w, r)
				}
			})
			client := Client{BaseURL: "http://openfga.test", HTTP: &http.Client{Transport: handlerTransport{handler}}}
			hash, count, modelHash, err := client.Verify(context.Background(), "store-1", "model-1")
			if modelID == "other-model" {
				if !errors.Is(err, ErrProjectionMismatch) || reads != 0 {
					t.Fatalf("wrong model accepted: hash=%s count=%d model=%s err=%v reads=%d", hash, count, modelHash, err, reads)
				}
				return
			}
			expected, _, _ := DigestTuples([]Tuple{tuple})
			expectedModel, _ := DigestModel([]byte(`{"schema_version":"1.1","type_definitions":[]}`))
			if err != nil || hash != expected || count != 1 || modelHash != expectedModel || reads != 1 {
				t.Fatalf("verification: hash=%s count=%d model=%s err=%v reads=%d", hash, count, modelHash, err, reads)
			}
		})
	}
}

func TestPrepareWithOpenFGA(t *testing.T) {
	baseURL := os.Getenv("OPENFGA_TEST_URL")
	if baseURL == "" {
		t.Skip("set OPENFGA_TEST_URL to run the OpenFGA integration test")
	}
	tuples := make([]Tuple, 135)
	for i := range tuples {
		tuples[i] = Tuple{Object: "resource:one", Relation: "owner", User: fmt.Sprintf("user:%03d", i)}
	}
	prepared, err := (Client{BaseURL: baseURL}).Prepare(context.Background(), Projection{
		Name: "projection-test-" + strings.ReplaceAll(t.Name(), "/", "-"), Model: json.RawMessage(testModel), Tuples: tuples,
	})
	if err != nil {
		t.Fatal(err)
	}
	if prepared.RelationshipCount != len(tuples) || prepared.RelationshipSHA256 == "" || prepared.StoreID == "" || prepared.ModelID == "" {
		t.Fatalf("bad prepared projection: %+v", prepared)
	}
}
