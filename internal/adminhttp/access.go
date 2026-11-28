package adminhttp

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"approvalrouter/internal/cabinet"
	"approvalrouter/internal/catalogpg"
	"golang.org/x/crypto/bcrypt"
)

var ErrForbidden = errors.New("cabinet permission denied")

type actor struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Role string `json:"role"`
}
type actorKey struct{}

func requestActor(ctx context.Context) actor { a, _ := ctx.Value(actorKey{}).(actor); return a }

type session struct {
	Actor   actor
	CSRF    string
	Expires time.Time
}
type Access struct {
	mu       sync.Mutex
	accounts map[string]cabinet.Account
	sessions map[string]session
	dummy    []byte
}

func NewAccess(accounts []cabinet.Account) (*Access, error) {
	a := &Access{accounts: map[string]cabinet.Account{}, sessions: map[string]session{}}
	for _, account := range accounts {
		if err := account.Validate(); err != nil {
			return nil, err
		}
		if _, exists := a.accounts[account.ID]; exists {
			return nil, errors.New("duplicate cabinet account")
		}
		a.accounts[account.ID] = account
	}
	hash, err := bcrypt.GenerateFromPassword([]byte("unknown-account-password"), 10)
	if err != nil {
		return nil, err
	}
	a.dummy = hash
	return a, nil
}
func randomToken() (string, error) {
	data := make([]byte, 32)
	if _, err := rand.Read(data); err != nil {
		return "", err
	}
	return hex.EncodeToString(data), nil
}
func sameOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	return err == nil && u.Scheme == scheme && u.Host == r.Host && u.User == nil && u.Path == ""
}
func (a *Access) session(r *http.Request) (session, bool) {
	cookie, err := r.Cookie("cabinet_session")
	if err != nil {
		return session{}, false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	s, ok := a.sessions[cookie.Value]
	if ok && !s.Expires.After(time.Now()) {
		delete(a.sessions, cookie.Value)
		ok = false
	}
	return s, ok
}
func (s Server) cabinetSession(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if s.Access == nil {
		writeJSON(w, 200, map[string]any{"enabled": false})
		return
	}
	current, ok := s.Access.session(r)
	if !ok {
		writeJSON(w, 200, map[string]any{"enabled": true, "configured": len(s.Access.accounts) > 0, "user": nil})
		return
	}
	writeJSON(w, 200, map[string]any{"enabled": true, "configured": true, "user": current.Actor, "csrf_token": current.CSRF})
}
func (s Server) cabinetLogin(w http.ResponseWriter, r *http.Request) {
	if s.Access == nil {
		writeError(w, ErrForbidden)
		return
	}
	if !sameOrigin(r) {
		writeError(w, ErrForbidden)
		return
	}
	var input struct {
		ID       string `json:"id"`
		Password string `json:"password"`
	}
	if err := decode(r, &input); err != nil {
		badRequest(w, err)
		return
	}
	account, exists := s.Access.accounts[input.ID]
	hash := s.Access.dummy
	if exists {
		hash = []byte(account.PasswordHash)
	}
	err := bcrypt.CompareHashAndPassword(hash, []byte(input.Password))
	if err != nil || !exists {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "Неверный логин или пароль"})
		return
	}
	token, err := randomToken()
	if err != nil {
		writeError(w, err)
		return
	}
	csrf, err := randomToken()
	if err != nil {
		writeError(w, err)
		return
	}
	a := actor{account.ID, account.Name, account.Role}
	s.Access.mu.Lock()
	for key, current := range s.Access.sessions {
		if !current.Expires.After(time.Now()) {
			delete(s.Access.sessions, key)
		}
	}
	if len(s.Access.sessions) >= 256 {
		s.Access.mu.Unlock()
		writeJSON(w, 429, map[string]string{"error": "Достигнут предел сессий кабинета"})
		return
	}
	if cookie, err := r.Cookie("cabinet_session"); err == nil {
		delete(s.Access.sessions, cookie.Value)
	}
	s.Access.sessions[token] = session{a, csrf, time.Now().Add(8 * time.Hour)}
	s.Access.mu.Unlock()
	http.SetCookie(w, &http.Cookie{Name: "cabinet_session", Value: token, Path: "/", HttpOnly: true, Secure: r.TLS != nil, SameSite: http.SameSiteStrictMode, MaxAge: 8 * 3600})
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, map[string]any{"enabled": true, "configured": true, "user": a, "csrf_token": csrf})
}
func (s Server) cabinetLogout(w http.ResponseWriter, r *http.Request) {
	if s.Access != nil {
		if cookie, err := r.Cookie("cabinet_session"); err == nil {
			s.Access.mu.Lock()
			delete(s.Access.sessions, cookie.Value)
			s.Access.mu.Unlock()
		}
	}
	http.SetCookie(w, &http.Cookie{Name: "cabinet_session", Value: "", Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteStrictMode})
	writeJSON(w, 200, map[string]bool{"logged_out": true})
}
func (s Server) protect(next http.Handler) http.Handler {
	if s.Access == nil {
		return next
	} // Unexported trusted test harness; Handler and routerd always configure Access.
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/admin/") {
			next.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		if r.URL.Path == "/admin/session" || r.URL.Path == "/admin/session/login" {
			next.ServeHTTP(w, r)
			return
		}
		current, ok := s.Access.session(r)
		if !ok {
			writeJSON(w, 401, map[string]string{"error": "Войдите в кабинет"})
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			if !sameOrigin(r) || r.Header.Get("X-CSRF-Token") != current.CSRF {
				writeError(w, ErrForbidden)
				return
			}
		}
		// All HTTP catalog publications go through an individually reviewed PR.
		if r.URL.Path == "/admin/publish" {
			writeJSON(w, 403, map[string]string{"error": "Публикация доступна только через «Принять и опубликовать» в PR"})
			return
		}
		if current.Actor.Role != "admin" && r.URL.Path == "/admin/inventory" {
			writeError(w, ErrForbidden)
			return
		}
		if current.Actor.Role != "admin" && r.Method != http.MethodGet {
			path := r.URL.Path
			if path == "/admin/inventory" {
				writeError(w, ErrForbidden)
				return
			}
			if strings.HasPrefix(path, "/admin/absence") || strings.HasSuffix(path, "/accept") || strings.HasSuffix(path, "/reject") || strings.HasPrefix(path, "/admin/pull-requests/") && strings.HasSuffix(path, "/prepare") {
				writeError(w, ErrForbidden)
				return
			}
		}
		s.areaProtect(next, w, r.WithContext(context.WithValue(r.Context(), actorKey{}, current.Actor)))
	})
}
func (s Server) authorizeDraft(r *http.Request, id string, ownOnly bool) error {
	if s.Access == nil {
		return nil
	}
	a := requestActor(r.Context())
	branch, err := s.Catalog.ReadDraftBranch(r.Context(), id)
	if a.Role == "admin" && !ownOnly && chief(r) {
		return nil
	}
	if err != nil || branch.OwnerID != a.ID {
		return ErrForbidden
	}
	return nil
}
func (s Server) authorizeProposal(r *http.Request, p catalogpg.PullRequest) error {
	if s.Access == nil {
		return ErrForbidden
	}
	a := requestActor(r.Context())
	if a.Role == "admin" && s.authorizeAreaPR(r, p, "edit") == nil || a.ID == p.AuthorID {
		return nil
	}
	return ErrForbidden
}

func (s Server) authorizeVersion(r *http.Request, id string) error {
	if s.Access == nil || requestActor(r.Context()).Role == "admin" && chief(r) {
		return nil
	}
	if authority(r.Context()).Config.Enabled {
		published, err := s.Catalog.PublishedVersion(r.Context(), id)
		if err != nil {
			return err
		}
		if published {
			return nil
		}
		ids, err := s.Catalog.PullRequestsForVersion(r.Context(), id)
		if err != nil {
			return err
		}
		for _, prID := range ids {
			p, err := s.Catalog.ReadPullRequest(r.Context(), prID)
			if err != nil {
				return err
			}
			if s.authorizeAreaPR(r, p, "view") == nil {
				return nil
			}
		}
		source, err := s.Catalog.ReadPreparedSource(r.Context(), id)
		if err != nil {
			return err
		}
		if source == nil {
			return ErrForbidden
		}
		return s.authorizeDraft(r, source.DraftID, false)
	}
	visible, err := s.Catalog.SharedVersion(r.Context(), id)
	if err != nil {
		return err
	}
	if visible {
		return nil
	}
	source, err := s.Catalog.ReadPreparedSource(r.Context(), id)
	if err != nil {
		return err
	}
	if source == nil {
		return ErrForbidden
	}
	return s.authorizeDraft(r, source.DraftID, false)
}
func (s Server) authorizeReview(r *http.Request, id string) error {
	if s.Access == nil {
		return nil
	}
	p, err := s.Catalog.ReadReview(r.Context(), id)
	if err != nil {
		return err
	}
	return s.authorizeVersion(r, p.CandidateVersionID)
}

func (s Server) writeDraft(w http.ResponseWriter, r *http.Request, status int, draft catalogpg.Draft) {
	if s.Access == nil {
		writeJSON(w, status, draftResponse(draft))
		return
	}
	branch, err := s.Catalog.ReadDraftBranch(r.Context(), draft.ID)
	if err != nil && !errors.Is(err, catalogpg.ErrDraftUnowned) {
		writeError(w, err)
		return
	}
	writeJSON(w, status, map[string]any{"id": draft.ID, "revision": draft.Revision, "graph_sha256": draft.GraphSHA256, "graph": json.RawMessage(draft.GraphJSON), "owner_id": branch.OwnerID, "base_version_id": branch.BaseVersionID})
}
