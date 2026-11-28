// This experiment calls OPA as a separate HTTP service from Go. It does not
// decide whether the MVP should embed Rego or run OPA as a service.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"time"
)

type decision struct {
	LayoutIDs []string `json:"layout_ids"`
	PolicyIDs []string `json:"policy_ids"`
}

func main() {
	base := flag.String("base", "http://127.0.0.1:18181", "local OPA HTTP root")
	flag.Parse()
	checks := []struct {
		name     string
		layouts  []string
		policies []string
	}{
		{"it", []string{"it_modify"}, []string{"it_owner", "it_high_criticality"}},
		{"it_read_without_policy", []string{"it_read"}, nil},
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for _, check := range checks {
		path := filepath.Join("experiments", "opa", "inputs", check.name+".json")
		actual, err := evaluate(ctx, *base, path)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		sort.Strings(actual.LayoutIDs)
		sort.Strings(actual.PolicyIDs)
		sort.Strings(check.layouts)
		sort.Strings(check.policies)
		if !equal(actual.LayoutIDs, check.layouts) || !equal(actual.PolicyIDs, check.policies) {
			fmt.Fprintf(os.Stderr, "%s: unexpected decision: %+v\n", check.name, actual)
			os.Exit(1)
		}
		fmt.Printf("%s: layouts=%v policies=%v\n", check.name, actual.LayoutIDs, actual.PolicyIDs)
	}
}

func evaluate(ctx context.Context, base, inputPath string) (decision, error) {
	input, err := os.ReadFile(inputPath)
	if err != nil {
		return decision{}, err
	}
	body, err := json.Marshal(struct {
		Input json.RawMessage `json:"input"`
	}{Input: input})
	if err != nil {
		return decision{}, err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/v1/data/approval/spike/decision", bytes.NewReader(body))
	if err != nil {
		return decision{}, err
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return decision{}, err
	}
	defer response.Body.Close()
	raw, err := io.ReadAll(response.Body)
	if err != nil {
		return decision{}, err
	}
	if response.StatusCode != http.StatusOK {
		return decision{}, fmt.Errorf("OPA %s: %s", response.Status, raw)
	}
	var result struct {
		Result *decision `json:"result"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return decision{}, err
	}
	if result.Result == nil {
		return decision{}, fmt.Errorf("OPA returned no decision for %s", inputPath)
	}
	return *result.Result, nil
}

func equal(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
