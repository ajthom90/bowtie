package api_test

import (
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// login signs username in and returns the token pair.
func login(t *testing.T, h http.Handler, username, password string) loginResp {
	t.Helper()
	rr := doJSON(t, h, "POST", "/api/v1/auth/login", map[string]string{
		"username": username,
		"password": password,
	}, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("login %s: %d %s", username, rr.Code, rr.Body.String())
	}
	return decodeLogin(t, rr)
}

func bearer(tok string) map[string]string {
	return map[string]string{"Authorization": "Bearer " + tok}
}

// assertSignedOut checks that neither half of pair works any more.
func assertSignedOut(t *testing.T, h http.Handler, what string, pair loginResp) {
	t.Helper()
	if rr := doJSON(t, h, "GET", "/api/v1/me", nil, bearer(pair.AccessToken)); rr.Code != http.StatusUnauthorized {
		t.Fatalf("%s: old access token = %d, want 401", what, rr.Code)
	}
	rr := doJSON(t, h, "POST", "/api/v1/auth/refresh", map[string]string{"refreshToken": pair.RefreshToken}, nil)
	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("%s: old refresh token = %d, want 401", what, rr.Code)
	}
}

func TestAdminPasswordResetEndsSessions(t *testing.T) {
	h, st, _ := testAPI(t)
	seedUser(t, st, "root", "rootpw", "admin")
	bob := seedUser(t, st, "bob", "oldpw", "viewer")
	adm := login(t, h, "root", "rootpw")
	bobTok := login(t, h, "bob", "oldpw")

	pw := "newpass12"
	rr := doJSON(t, h, "PATCH", "/api/v1/admin/users/"+strconv.FormatInt(bob.ID, 10),
		map[string]any{"password": pw}, bearer(adm.AccessToken))
	if rr.Code != http.StatusOK {
		t.Fatalf("admin reset: %d %s", rr.Code, rr.Body.String())
	}
	assertSignedOut(t, h, "after admin password reset", bobTok)
	login(t, h, "bob", "newpass12")

	// The admin who did the reset is unaffected.
	if rr := doJSON(t, h, "GET", "/api/v1/me", nil, bearer(adm.AccessToken)); rr.Code != http.StatusOK {
		t.Fatalf("admin's own session: %d", rr.Code)
	}
}

func TestRoleChangeEndsSessions(t *testing.T) {
	h, st, _ := testAPI(t)
	seedUser(t, st, "root", "rootpw", "admin")
	eve := seedUser(t, st, "eve", "evepw", "admin")
	adm := login(t, h, "root", "rootpw")
	eveTok := login(t, h, "eve", "evepw")

	// eve is an admin until demoted.
	if rr := doJSON(t, h, "GET", "/api/v1/admin/users", nil, bearer(eveTok.AccessToken)); rr.Code != http.StatusOK {
		t.Fatalf("eve as admin: %d", rr.Code)
	}
	rr := doJSON(t, h, "PATCH", "/api/v1/admin/users/"+strconv.FormatInt(eve.ID, 10),
		map[string]any{"role": "viewer"}, bearer(adm.AccessToken))
	if rr.Code != http.StatusOK {
		t.Fatalf("demote: %d %s", rr.Code, rr.Body.String())
	}
	if rr := doJSON(t, h, "GET", "/api/v1/admin/users", nil, bearer(eveTok.AccessToken)); rr.Code != http.StatusUnauthorized {
		t.Fatalf("demoted admin's old token on admin route = %d, want 401", rr.Code)
	}
	assertSignedOut(t, h, "after demotion", eveTok)

	// Signing in again gives a viewer session.
	again := login(t, h, "eve", "evepw")
	if rr := doJSON(t, h, "GET", "/api/v1/admin/users", nil, bearer(again.AccessToken)); rr.Code != http.StatusForbidden {
		t.Fatalf("demoted admin's new token on admin route = %d, want 403", rr.Code)
	}
}

func TestOtherUserEditsKeepSessions(t *testing.T) {
	h, st, _ := testAPI(t)
	seedUser(t, st, "root", "rootpw", "admin")
	bob := seedUser(t, st, "bob", "bobpw", "viewer")
	adm := login(t, h, "root", "rootpw")
	bobTok := login(t, h, "bob", "bobpw")

	// Changing limits, or "changing" the role to the one it already has,
	// does not sign the user out.
	rr := doJSON(t, h, "PATCH", "/api/v1/admin/users/"+strconv.FormatInt(bob.ID, 10),
		map[string]any{"maxStreams": 2, "role": "viewer"}, bearer(adm.AccessToken))
	if rr.Code != http.StatusOK {
		t.Fatalf("patch: %d %s", rr.Code, rr.Body.String())
	}
	if rr := doJSON(t, h, "GET", "/api/v1/me", nil, bearer(bobTok.AccessToken)); rr.Code != http.StatusOK {
		t.Fatalf("bob after limits edit: %d", rr.Code)
	}
	rr = doJSON(t, h, "POST", "/api/v1/auth/refresh", map[string]string{"refreshToken": bobTok.RefreshToken}, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("bob refresh after limits edit: %d", rr.Code)
	}
}

func TestDeleteUserEndsSessions(t *testing.T) {
	h, st, _ := testAPI(t)
	seedUser(t, st, "root", "rootpw", "admin")
	eve := seedUser(t, st, "eve", "evepw", "admin")
	adm := login(t, h, "root", "rootpw")
	eveTok := login(t, h, "eve", "evepw")

	rr := doJSON(t, h, "DELETE", "/api/v1/admin/users/"+strconv.FormatInt(eve.ID, 10), nil, bearer(adm.AccessToken))
	if rr.Code != http.StatusNoContent {
		t.Fatalf("delete: %d %s", rr.Code, rr.Body.String())
	}
	if rr := doJSON(t, h, "GET", "/api/v1/admin/users", nil, bearer(eveTok.AccessToken)); rr.Code != http.StatusUnauthorized {
		t.Fatalf("deleted admin's token on admin route = %d, want 401", rr.Code)
	}
	assertSignedOut(t, h, "after delete", eveTok)
}

// Access tokens issued before this change have no "tv" claim. They must keep
// working (version 0 matches the column default) so upgrading the server
// doesn't sign everyone out.
func TestAccessTokenWithoutVersionClaim(t *testing.T) {
	h, st, a := testAPI(t)
	u := seedUser(t, st, "alice", "pw", "viewer")
	now := time.Now().UTC()
	legacy := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
		"sub":      strconv.FormatInt(u.ID, 10),
		"username": u.Username,
		"role":     u.Role,
		"iat":      now.Unix(),
		"exp":      now.Add(15 * time.Minute).Unix(),
	})
	raw, err := legacy.SignedString(a.Secret)
	if err != nil {
		t.Fatal(err)
	}
	if rr := doJSON(t, h, "GET", "/api/v1/me", nil, bearer(raw)); rr.Code != http.StatusOK {
		t.Fatalf("legacy token: %d %s", rr.Code, rr.Body.String())
	}
	// ...until the user's sessions are revoked.
	if err := st.RevokeSessions(u.ID); err != nil {
		t.Fatal(err)
	}
	if rr := doJSON(t, h, "GET", "/api/v1/me", nil, bearer(raw)); rr.Code != http.StatusUnauthorized {
		t.Fatalf("legacy token after revoke: %d, want 401", rr.Code)
	}
}
