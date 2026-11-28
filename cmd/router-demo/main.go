package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	routev1 "approvalrouter/api/route/v1"
	routeclient "approvalrouter/client/route"
	"approvalrouter/internal/review"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/protobuf/encoding/protojson"
)

var demoClient = http.DefaultClient
var demoCSRF string
var demoCabinetEnabled bool

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	admin := os.Getenv("ADMIN_URL")
	if admin == "" {
		admin = "http://router:8081"
	}
	grpcAddress := os.Getenv("ROUTE_GRPC_ADDR")
	if grpcAddress == "" {
		grpcAddress = "router:50051"
	}
	command := "bootstrap"
	if len(os.Args) > 1 {
		command = os.Args[1]
	}
	if command != "check" {
		if err := connectCabinet(admin); err != nil {
			return err
		}
	}
	switch command {
	case "bootstrap":
		return bootstrap(admin)
	case "publish":
		if demoCabinetEnabled {
			if len(os.Args) != 6 && !(len(os.Args) == 7 && os.Args[6] == "--ack-common-changes") {
				return fmt.Errorf("usage: router-demo publish PR_ID PR_REVISION REVIEW_ID RESULT_SHA256 [--ack-common-changes]")
			}
			revision, err := strconv.ParseInt(os.Args[3], 10, 64)
			if err != nil {
				return err
			}
			if err := post(admin+"/admin/pull-requests/"+url.PathEscape(os.Args[2])+"/accept", map[string]any{"expected_revision": revision, "review_id": os.Args[4], "approved_result_sha256": os.Args[5], "acknowledge_common_changes": len(os.Args) == 7}, nil); err != nil {
				return err
			}
		} else {
			if len(os.Args) != 4 {
				return fmt.Errorf("usage: router-demo publish REVIEW_ID RESULT_SHA256")
			}
			if err := post(admin+"/admin/publish", map[string]string{"review_id": os.Args[2], "approved_result_sha256": os.Args[3]}, nil); err != nil {
				return err
			}
		}
		fmt.Println("Версия опубликована. Проверка рабочего gRPC:")
		return check(grpcAddress)
	case "check":
		return check(grpcAddress)
	case "draft":
		if len(os.Args) != 4 {
			return fmt.Errorf("usage: router-demo draft CATALOG_FILE DRAFT_ID")
		}
		return ensureDraft(admin, os.Args[2], os.Args[3])
	default:
		return fmt.Errorf("unknown command %q: use bootstrap, draft, publish or check", command)
	}
}

// A seed is a one-time draft import. Restarts must preserve the operator's edits
// and never prepare or publish the catalog on their behalf.
func ensureDraft(admin, filename, draftID string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, admin+"/admin/drafts/"+url.PathEscape(draftID), nil)
	if err != nil {
		return err
	}
	response, err := demoClient.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	switch response.StatusCode {
	case http.StatusOK:
		fmt.Printf("Черновик %s уже существует. Сохранённые изменения оставлены без перезаписи.\n", draftID)
		return nil
	case http.StatusNotFound:
		content, err := os.ReadFile(filename)
		if err != nil {
			return err
		}
		input := map[string]any{"id": draftID, "graph": json.RawMessage(content)}
		if demoCabinetEnabled {
			var active struct {
				Active *struct {
					VersionID string `json:"version_id"`
				} `json:"active"`
			}
			if err := demoGet(admin+"/admin/active", &active); err != nil {
				return err
			}
			if active.Active != nil {
				input["base_version_id"] = active.Active.VersionID
			}
		}
		if err := post(admin+"/admin/drafts", input, nil); err != nil {
			return err
		}
		fmt.Printf("Создан черновик %s. Активная конфигурация не изменена.\n", draftID)
		fmt.Printf("Откройте в UI: /#/catalog/resources?draft=%s\n", url.QueryEscape(draftID))
		return nil
	default:
		return fmt.Errorf("read draft %q: HTTP %d", draftID, response.StatusCode)
	}
}

func bootstrap(admin string) error {
	content, err := os.ReadFile("/examples/demo/catalog.json")
	if err != nil {
		return err
	}
	random := make([]byte, 6)
	if _, err := rand.Read(random); err != nil {
		return err
	}
	id := hex.EncodeToString(random)
	draftID, versionID := "demo-draft-"+id, "demo-version-"+id
	input := map[string]any{"id": draftID, "graph": json.RawMessage(content)}
	if demoCabinetEnabled {
		var active struct {
			Active *struct {
				VersionID string `json:"version_id"`
			} `json:"active"`
		}
		if err := demoGet(admin+"/admin/active", &active); err != nil {
			return err
		}
		if active.Active != nil {
			input["base_version_id"] = active.Active.VersionID
		}
	}
	if err := post(admin+"/admin/drafts", input, nil); err != nil {
		return err
	}
	if demoCabinetEnabled {
		return bootstrapProposal(admin, draftID)
	}
	if err := post(admin+"/admin/prepare", map[string]any{"version_id": versionID, "draft_id": draftID, "expected_revision": 1}, nil); err != nil {
		return err
	}
	var preview review.Preview
	if err := post(admin+"/admin/previews", map[string]string{"candidate_version_id": versionID}, &preview); err != nil {
		return err
	}
	fmt.Printf("Предпросмотр %s для версии %s (все обязательные проверки: %t)\n", preview.ID, versionID, preview.Passed)
	for _, check := range preview.Cases {
		fmt.Printf("  %s: ожидается %s, пройдена=%t, отличается от активной=%t\n", check.ID, check.Expected, check.Passed, check.Changed)
	}
	if !preview.Passed {
		return fmt.Errorf("mandatory checks failed; publication is blocked")
	}
	fmt.Printf("Проверьте результат: http://localhost:18081/admin/previews/%s\n", preview.ID)
	fmt.Printf("Для явной публикации выполните:\n  docker compose --profile demo run --rm demo publish %s %s\n", preview.ID, preview.ResultSHA256)
	return nil
}

func post(url string, input any, output any) error {
	encoded, err := json.Marshal(input)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(encoded))
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-CSRF-Token", demoCSRF)
	response, err := demoClient.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, 2<<20))
	if err != nil {
		return err
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return fmt.Errorf("%s: HTTP %d: %s", url, response.StatusCode, data)
	}
	if output != nil {
		return json.Unmarshal(data, output)
	}
	return nil
}

func check(address string) error {
	connection, err := grpc.NewClient(address, grpc.WithTransportCredentials(insecure.NewCredentials()), grpc.WithDisableRetry())
	if err != nil {
		return err
	}
	defer connection.Close()
	client, err := routeclient.New(routev1.NewRouteServiceClient(connection), routeclient.DefaultOptions())
	if err != nil {
		return err
	}
	for _, item := range []struct{ name, resource, access string }{
		{"ИТ", "pg143", "modify"}, {"Финансы", "payments", "export"}, {"Склад", "forklift", "operate"},
	} {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		result, err := client.CalculateRoute(ctx, &routev1.AccessRequest{RequesterId: "requester", ResourceId: item.resource, AccessTypeId: item.access})
		cancel()
		if err != nil {
			return fmt.Errorf("%s: %w", item.name, err)
		}
		encoded, err := protojson.MarshalOptions{Multiline: false}.Marshal(result)
		if err != nil {
			return err
		}
		fmt.Printf("%s: %s\n", item.name, encoded)
	}
	return nil
}

func demoGet(endpoint string, output any) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	response, err := demoClient.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != 200 {
		return fmt.Errorf("%s: HTTP %d", endpoint, response.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(response.Body, 2<<20)).Decode(output)
}
func connectCabinet(admin string) error {
	var session struct {
		Enabled    bool `json:"enabled"`
		Configured bool `json:"configured"`
	}
	if err := demoGet(admin+"/admin/session", &session); err != nil {
		return err
	}
	demoCabinetEnabled = session.Enabled
	if !session.Enabled {
		return nil
	}
	if !session.Configured {
		return fmt.Errorf("configure ADMIN_ACCOUNTS_FILE before using the cabinet")
	}
	id, file := os.Getenv("ADMIN_LOGIN_ID"), os.Getenv("ADMIN_PASSWORD_FILE")
	if id == "" || file == "" {
		return fmt.Errorf("set ADMIN_LOGIN_ID and ADMIN_PASSWORD_FILE for the demo client")
	}
	password, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	jar, err := cookiejar.New(nil)
	if err != nil {
		return err
	}
	demoClient = &http.Client{Jar: jar, Timeout: 60 * time.Second}
	var login struct {
		CSRF string `json:"csrf_token"`
	}
	if err := post(admin+"/admin/session/login", map[string]string{"id": id, "password": strings.TrimRight(string(password), "\r\n")}, &login); err != nil {
		return err
	}
	demoCSRF = login.CSRF
	return nil
}
func bootstrapProposal(admin, draftID string) error {
	var proposal struct {
		ID       string `json:"id"`
		Revision int64  `json:"revision"`
	}
	if err := post(admin+"/admin/pull-requests", map[string]any{"draft_id": draftID, "expected_revision": 1, "title": "Демонстрационная конфигурация", "description": "Проверить пример перед первой публикацией."}, &proposal); err != nil {
		return err
	}
	var prepared struct {
		PR struct {
			Revision int64 `json:"revision"`
		} `json:"pull_request"`
		Preview review.Preview `json:"preview"`
	}
	if err := post(admin+"/admin/pull-requests/"+url.PathEscape(proposal.ID)+"/prepare", map[string]any{"expected_revision": proposal.Revision}, &prepared); err != nil {
		return err
	}
	fmt.Printf("PR %s: обязательные проверки пройдены=%t. Рабочая версия не изменена.\n", proposal.ID, prepared.Preview.Passed)
	fmt.Printf("Откройте /#/cabinet?pr=%s и рассмотрите результат.\n", url.QueryEscape(proposal.ID))
	fmt.Printf("Для явного принятия: router-demo publish %s %d %s %s\n", proposal.ID, prepared.PR.Revision, prepared.Preview.ID, prepared.Preview.ResultSHA256)
	return nil
}
