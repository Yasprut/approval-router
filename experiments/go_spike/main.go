// This program checks the HTTP integration shape of the two ReBAC candidates.
// It is an experiment, not the production relationship adapter.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"sort"
	"time"

	"approvalrouter/internal/rebac/openfga"
)

func main() {
	engine := flag.String("engine", "", "openfga or spicedb")
	base := flag.String("base", "", "local HTTP API root")
	store := flag.String("store", "", "OpenFGA store ID")
	model := flag.String("model", "", "OpenFGA authorization model ID")
	token := flag.String("token", "", "SpiceDB local preshared key")
	flag.Parse()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var people []string
	var err error
	switch *engine {
	case "openfga":
		people, err = openFGACandidates(ctx, *base, *store, *model)
	case "spicedb":
		people, err = spiceDBCandidates(ctx, *base, *token)
	default:
		err = fmt.Errorf("unknown engine %q", *engine)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Printf("%s: %v\n", *engine, people)
	if len(people) != 2 || people[0] != "anna" || people[1] != "boris" {
		os.Exit(1)
	}
}

func openFGACandidates(ctx context.Context, base, store, model string) ([]string, error) {
	if store == "" || model == "" {
		return nil, errors.New("OpenFGA store and model IDs are required")
	}
	request := map[string]any{
		"authorization_model_id": model,
		"object":                 map[string]string{"type": "role_binding", "id": openfga.RoleBindingID("pg143", "technical_owner")},
		"relation":               "assignee",
		"user_filters":           []map[string]string{{"type": "user"}},
		"consistency":            "HIGHER_CONSISTENCY",
	}
	body, err := postJSON(ctx, base+"/stores/"+store+"/list-users", "", request)
	if err != nil {
		return nil, err
	}
	var response struct {
		Users []struct {
			Object struct {
				ID string `json:"id"`
			} `json:"object"`
		} `json:"users"`
	}
	if err := json.Unmarshal(body, &response); err != nil {
		return nil, err
	}
	people := make([]string, 0, len(response.Users))
	for _, user := range response.Users {
		people = append(people, user.Object.ID)
	}
	sort.Strings(people)
	return people, nil
}

func spiceDBCandidates(ctx context.Context, base, token string) ([]string, error) {
	request := map[string]any{
		"resource":          map[string]string{"objectType": "role_binding", "objectId": openfga.RoleBindingID("pg143", "technical_owner")},
		"permission":        "candidate",
		"subjectObjectType": "user",
		"consistency":       map[string]bool{"fullyConsistent": true},
	}
	body, err := postJSON(ctx, base+"/v1/permissions/subjects", token, request)
	if err != nil {
		return nil, err
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	var people []string
	for {
		var item struct {
			Result struct {
				Subject struct {
					ID string `json:"subjectObjectId"`
				} `json:"subject"`
			} `json:"result"`
			Error json.RawMessage `json:"error"`
		}
		if err := decoder.Decode(&item); err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return nil, err
		}
		if len(item.Error) != 0 {
			return nil, fmt.Errorf("SpiceDB stream error: %s", item.Error)
		}
		people = append(people, item.Result.Subject.ID)
	}
	sort.Strings(people)
	return people, nil
}

func postJSON(ctx context.Context, url, token string, payload any) ([]byte, error) {
	encoded, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(encoded))
	if err != nil {
		return nil, err
	}
	request.Header.Set("Content-Type", "application/json")
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		return nil, err
	}
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: %s", response.Status, body)
	}
	return body, nil
}
