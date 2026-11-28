package adminhttp

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"approvalrouter/internal/cabinet"
	"golang.org/x/crypto/bcrypt"
)

func testAccounts(t *testing.T) []cabinet.Account {
	t.Helper()
	hash, err := bcrypt.GenerateFromPassword([]byte("test-password"), 10)
	if err != nil {
		t.Fatal(err)
	}
	return []cabinet.Account{{ID: "editor1", Name: "Первый редактор", Role: "editor", PasswordHash: string(hash)}, {ID: "editor2", Name: "Второй редактор", Role: "editor", PasswordHash: string(hash)}, {ID: "admin", Name: "Администратор", Role: "admin", PasswordHash: string(hash)}}
}
func TestCabinetSessionsAndServerPermissions(t *testing.T) {
	access, err := NewAccess(testAccounts(t))
	if err != nil {
		t.Fatal(err)
	}
	handler := Server{Access: access}.Handler()
	call := func(method, path, body string, cookie *http.Cookie, csrf, origin string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		if cookie != nil {
			r.AddCookie(cookie)
		}
		r.Header.Set("X-CSRF-Token", csrf)
		r.Header.Set("Origin", origin)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	if w := call("GET", "/healthz", "", nil, "", ""); w.Code != 200 {
		t.Fatal(w.Code)
	}
	if w := call("GET", "/admin/drafts", "", nil, "", ""); w.Code != 401 {
		t.Fatal(w.Code)
	}
	if w := call("POST", "/admin/session/login", `{"id":"editor1","password":"test-password"}`, nil, "", "http://evil.test"); w.Code != 403 {
		t.Fatal(w.Code)
	}
	if w := call("POST", "/admin/session/login", `{"id":"admin","password":"wrong"}`, nil, "", ""); w.Code != 401 {
		t.Fatal(w.Code)
	}
	w := call("POST", "/admin/session/login", `{"id":"editor1","password":"test-password"}`, nil, "", "")
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	var login struct {
		CSRF string `json:"csrf_token"`
	}
	json.Unmarshal(w.Body.Bytes(), &login)
	cookie := w.Result().Cookies()[0]
	if !cookie.HttpOnly || cookie.SameSite != http.SameSiteStrictMode {
		t.Fatal(cookie)
	}
	if w = call("POST", "/admin/publish", `{}`, cookie, login.CSRF, ""); w.Code != 403 {
		t.Fatal(w.Code)
	}
	if w = call("POST", "/admin/pull-requests/p/accept", `{}`, cookie, login.CSRF, ""); w.Code != 403 {
		t.Fatal(w.Code)
	}
	if w = call("POST", "/admin/session/logout", `{}`, cookie, "wrong", ""); w.Code != 403 {
		t.Fatal(w.Code)
	}
	if w = call("POST", "/admin/session/logout", `{}`, cookie, login.CSRF, ""); w.Code != 200 {
		t.Fatal(w.Code)
	}
	if w = call("GET", "/admin/drafts", "", cookie, "", ""); w.Code != 401 {
		t.Fatal(w.Code)
	}
	// Expired cookies do not authorize a request.
	access.sessions["expired"] = session{Actor: actor{ID: "admin", Role: "admin"}, Expires: time.Now().Add(-time.Hour)}
	if w = call("GET", "/admin/drafts", "", &http.Cookie{Name: "cabinet_session", Value: "expired"}, "", ""); w.Code != 401 {
		t.Fatal(w.Code)
	}
}
func TestUnconfiguredCabinetDoesNotFallBackToTrustedWrites(t *testing.T) {
	a, err := NewAccess(nil)
	if err != nil {
		t.Fatal(err)
	}
	handler := Server{Access: a}.Handler()
	r := httptest.NewRequest("POST", "/admin/drafts", bytes.NewBufferString(`{}`))
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	if w.Code != 401 {
		t.Fatal(w.Code)
	}
}

func TestDefaultHandlerRequiresLoginEvenWithoutAccessConfiguration(t *testing.T) {
	w := httptest.NewRecorder()
	Server{}.Handler().ServeHTTP(w, httptest.NewRequest("POST", "/admin/drafts", bytes.NewBufferString(`{}`)))
	if w.Code != http.StatusUnauthorized {
		t.Fatal(w.Code)
	}
}
