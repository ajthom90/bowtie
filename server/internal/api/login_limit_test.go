package api_test

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

func loginFrom(t *testing.T, h http.Handler, ip, username, password string) *httptest.ResponseRecorder {
	t.Helper()
	body := fmt.Sprintf(`{"username":%q,"password":%q}`, username, password)
	req := httptest.NewRequest("POST", "/api/v1/auth/login", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.RemoteAddr = ip + ":40000"
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	return rr
}

func wantTooMany(t *testing.T, rr *httptest.ResponseRecorder) {
	t.Helper()
	if rr.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want 429, body=%s", rr.Code, rr.Body.String())
	}
	secs, err := strconv.Atoi(rr.Header().Get("Retry-After"))
	if err != nil || secs <= 0 || secs > 15*60 {
		t.Fatalf("Retry-After = %q, want 1..900", rr.Header().Get("Retry-After"))
	}
}

func TestLoginLockedPerUsername(t *testing.T) {
	h, st, _ := testAPI(t)
	seedUser(t, st, "alice", "alicepass", "viewer")

	// Failures spread over many addresses still count against the username.
	for i := 0; i < 10; i++ {
		rr := loginFrom(t, h, fmt.Sprintf("198.51.100.%d", i), "alice", "wrong")
		if rr.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d: status = %d, want 401", i, rr.Code)
		}
	}
	// Now even the right password is refused, from a fresh address, and
	// the username match ignores case.
	wantTooMany(t, loginFrom(t, h, "203.0.113.9", "alice", "alicepass"))
	wantTooMany(t, loginFrom(t, h, "203.0.113.9", "ALICE", "alicepass"))

	// Other accounts are unaffected.
	seedUser(t, st, "bob", "bobpass123", "viewer")
	if rr := loginFrom(t, h, "203.0.113.9", "bob", "bobpass123"); rr.Code != http.StatusOK {
		t.Fatalf("bob login = %d, want 200", rr.Code)
	}
}

func TestLoginLockedPerClient(t *testing.T) {
	h, st, _ := testAPI(t)
	seedUser(t, st, "alice", "alicepass", "viewer")

	// Guessing across many usernames (existing or not) from one address.
	for i := 0; i < 20; i++ {
		rr := loginFrom(t, h, "198.51.100.7", fmt.Sprintf("user%d", i), "guess")
		if rr.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d: status = %d, want 401", i, rr.Code)
		}
	}
	wantTooMany(t, loginFrom(t, h, "198.51.100.7", "alice", "alicepass"))

	// A different address can still sign in.
	if rr := loginFrom(t, h, "198.51.100.8", "alice", "alicepass"); rr.Code != http.StatusOK {
		t.Fatalf("other client login = %d, want 200", rr.Code)
	}
}

func TestLoginSuccessResetsUsernameFailures(t *testing.T) {
	h, st, _ := testAPI(t)
	seedUser(t, st, "alice", "alicepass", "viewer")

	for i := 0; i < 9; i++ {
		loginFrom(t, h, "198.51.100.1", "alice", "wrong")
	}
	if rr := loginFrom(t, h, "198.51.100.1", "alice", "alicepass"); rr.Code != http.StatusOK {
		t.Fatalf("login = %d, want 200", rr.Code)
	}
	// The counter starts over, so nine more mistakes are still allowed.
	for i := 0; i < 9; i++ {
		if rr := loginFrom(t, h, "198.51.100.2", "alice", "wrong"); rr.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d after reset: status = %d, want 401", i, rr.Code)
		}
	}
}

func TestLoginRejectsOversizedBody(t *testing.T) {
	h, st, _ := testAPI(t)
	seedUser(t, st, "alice", "alicepass", "viewer")

	var body bytes.Buffer
	body.WriteString(`{"username":"`)
	body.Write(bytes.Repeat([]byte("A"), 2<<20))
	body.WriteString(`","password":"x"}`)
	req := httptest.NewRequest("POST", "/api/v1/auth/login", &body)
	req.Header.Set("Content-Type", "application/json")
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rr.Code)
	}
}

func TestNewPasswordsNeedEightCharacters(t *testing.T) {
	h, st, _ := testAPI(t)
	seedUser(t, st, "admin", "adminpass", "admin")
	seedUser(t, st, "alice", "short", "viewer") // existing short passwords still log in

	adminTok := decodeLogin(t, doJSON(t, h, "POST", "/api/v1/auth/login", map[string]string{
		"username": "admin", "password": "adminpass",
	}, nil))
	adminH := map[string]string{"Authorization": "Bearer " + adminTok.AccessToken}

	rr := doJSON(t, h, "POST", "/api/v1/admin/users", map[string]any{
		"username": "bob", "password": "1234567", "role": "viewer",
	}, adminH)
	if rr.Code != http.StatusBadRequest || !strings.Contains(rr.Body.String(), "at least 8") {
		t.Fatalf("create short = %d %s, want 400", rr.Code, rr.Body.String())
	}

	aliceLogin := doJSON(t, h, "POST", "/api/v1/auth/login", map[string]string{
		"username": "alice", "password": "short",
	}, nil)
	if aliceLogin.Code != http.StatusOK {
		t.Fatalf("existing short password login = %d, want 200", aliceLogin.Code)
	}
	alice := decodeLogin(t, aliceLogin)

	rr = doJSON(t, h, "PATCH", fmt.Sprintf("/api/v1/admin/users/%d", alice.User.ID), map[string]any{
		"password": "", "maxQuality": "low",
	}, adminH)
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("patch empty password = %d, want 400", rr.Code)
	}
	// The rejected patch changed nothing else either.
	u, err := st.UserByUsername("alice")
	if err != nil {
		t.Fatal(err)
	}
	if u.MaxQuality != "" {
		t.Fatalf("maxQuality = %q after rejected patch, want unchanged", u.MaxQuality)
	}

	rr = doJSON(t, h, "POST", "/api/v1/me/password", map[string]string{
		"currentPassword": "short", "newPassword": "tiny",
	}, map[string]string{"Authorization": "Bearer " + alice.AccessToken})
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("change to short = %d, want 400", rr.Code)
	}
}
