package auth_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/ajthom90/bowtie/server/internal/auth"
	"github.com/ajthom90/bowtie/server/internal/store"
)

func TestAdminRouteForbiddenForViewer(t *testing.T) {
	a, s := openTestAuth(t)
	// Middleware validates JWTs with time.Now(); issue tokens at now.
	now := time.Now().UTC()
	createdAt := time.Date(2026, 8, 4, 12, 0, 0, 0, time.UTC)

	viewerID, err := s.CreateUser(store.User{
		Username:     "viewer1",
		PasswordHash: "hash",
		Role:         "viewer",
		CreatedAt:    createdAt,
	})
	if err != nil {
		t.Fatalf("CreateUser viewer: %v", err)
	}
	viewer, err := s.UserByID(viewerID)
	if err != nil {
		t.Fatalf("UserByID: %v", err)
	}

	adminID, err := s.CreateUser(store.User{
		Username:     "admin1",
		PasswordHash: "hash",
		Role:         "admin",
		CreatedAt:    createdAt,
	})
	if err != nil {
		t.Fatalf("CreateUser admin: %v", err)
	}
	admin, err := s.UserByID(adminID)
	if err != nil {
		t.Fatalf("UserByID: %v", err)
	}

	stub := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})
	h := auth.RequireAdmin(a)(stub)

	// No auth → 401
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest("GET", "/admin", nil))
	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("no auth status = %d, want 401", rr.Code)
	}

	// Viewer → 403
	viewerTok, err := a.NewAccessToken(viewer, now)
	if err != nil {
		t.Fatalf("NewAccessToken viewer: %v", err)
	}
	req := httptest.NewRequest("GET", "/admin", nil)
	req.Header.Set("Authorization", "Bearer "+viewerTok)
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != http.StatusForbidden {
		t.Fatalf("viewer status = %d, want 403, body=%q", rr.Code, rr.Body.String())
	}
	var errBody struct {
		Error string `json:"error"`
	}
	if err := json.NewDecoder(rr.Body).Decode(&errBody); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if errBody.Error == "" {
		t.Fatal("expected error message")
	}

	// Admin → 200
	adminTok, err := a.NewAccessToken(admin, now)
	if err != nil {
		t.Fatalf("NewAccessToken admin: %v", err)
	}
	req = httptest.NewRequest("GET", "/admin", nil)
	req.Header.Set("Authorization", "Bearer "+adminTok)
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("admin status = %d, want 200, body=%q", rr.Code, rr.Body.String())
	}
	if rr.Body.String() != "ok" {
		t.Fatalf("body = %q", rr.Body.String())
	}
}

// RequireAdmin checks the role in the database, not the one in the token.
func TestAdminRouteUsesCurrentRole(t *testing.T) {
	a, s := openTestAuth(t)
	id, err := s.CreateUser(store.User{Username: "eve", PasswordHash: "hash", Role: "admin", CreatedAt: time.Now().UTC()})
	if err != nil {
		t.Fatal(err)
	}
	u, err := s.UserByID(id)
	if err != nil {
		t.Fatal(err)
	}
	tok, err := a.NewAccessToken(u, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	h := auth.RequireAdmin(a)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	call := func() int {
		req := httptest.NewRequest("GET", "/admin", nil)
		req.Header.Set("Authorization", "Bearer "+tok)
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, req)
		return rr.Code
	}
	if c := call(); c != http.StatusOK {
		t.Fatalf("admin: %d", c)
	}
	// Demote directly in the store (no session revoke): the token still says
	// "admin" but the route must refuse it.
	u.Role = "viewer"
	if err := s.UpdateUser(u); err != nil {
		t.Fatal(err)
	}
	if c := call(); c != http.StatusForbidden {
		t.Fatalf("demoted in DB: %d, want 403", c)
	}
	if err := s.DeleteUser(id); err != nil {
		t.Fatal(err)
	}
	if c := call(); c != http.StatusUnauthorized {
		t.Fatalf("deleted: %d, want 401", c)
	}
}

// An access token tied to a session stops when that session is signed out.
func TestSessionTokenStopsWhenSessionDeleted(t *testing.T) {
	a, s := openTestAuth(t)
	id, err := s.CreateUser(store.User{Username: "sam", PasswordHash: "hash", Role: "viewer", CreatedAt: time.Now().UTC()})
	if err != nil {
		t.Fatal(err)
	}
	u, _ := s.UserByID(id)
	now := time.Now().UTC()
	_, sid, err := a.NewSession(id, auth.DeviceInfo{}, now)
	if err != nil {
		t.Fatal(err)
	}
	withSid, _ := a.NewSessionAccessToken(u, sid, now)
	noSid, _ := a.NewAccessToken(u, now)
	h := auth.RequireUser(a)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, _ := auth.ClaimsFrom(r.Context())
		if c.SessionID != sid && c.SessionID != "" {
			t.Errorf("claims sid = %q", c.SessionID)
		}
		w.WriteHeader(http.StatusOK)
	}))
	call := func(tok string) int {
		req := httptest.NewRequest("GET", "/x", nil)
		req.Header.Set("Authorization", "Bearer "+tok)
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, req)
		return rr.Code
	}
	if c := call(withSid); c != http.StatusOK {
		t.Fatalf("live session: %d", c)
	}
	if ok, err := s.DeleteSession(id, sid); err != nil || !ok {
		t.Fatalf("delete: %v %v", ok, err)
	}
	if c := call(withSid); c != http.StatusUnauthorized {
		t.Fatalf("deleted session: %d, want 401", c)
	}
	if _, err := a.Authenticate(withSid, now); err == nil {
		t.Fatal("Authenticate accepted a signed-out session")
	}
	// Tokens from before sessions were tracked carry no sid and still work.
	if c := call(noSid); c != http.StatusOK {
		t.Fatalf("no-sid token: %d", c)
	}
}

// Authenticate applies the same current-row checks as RequireUser.
func TestAuthenticateChecksCurrentUser(t *testing.T) {
	a, s := openTestAuth(t)
	id, err := s.CreateUser(store.User{Username: "eve", PasswordHash: "hash", Role: "admin", CreatedAt: time.Now().UTC()})
	if err != nil {
		t.Fatal(err)
	}
	u, err := s.UserByID(id)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	tok, err := a.NewAccessToken(u, now)
	if err != nil {
		t.Fatal(err)
	}
	u.Role = "viewer"
	if err := s.UpdateUser(u); err != nil {
		t.Fatal(err)
	}
	c, err := a.Authenticate(tok, now)
	if err != nil || c.Role != "viewer" {
		t.Fatalf("Authenticate after demotion = %+v, %v; want role viewer", c, err)
	}
	if err := s.RevokeSessions(id); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Authenticate(tok, now); err == nil {
		t.Fatal("Authenticate accepted a token from before RevokeSessions")
	}
}
