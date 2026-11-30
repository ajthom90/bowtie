package auth

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
)

type claimsContextKey struct{}

// ClaimsFrom returns the Claims stored by RequireUser, if any.
func ClaimsFrom(ctx context.Context) (Claims, bool) {
	c, ok := ctx.Value(claimsContextKey{}).(Claims)
	return c, ok
}

// RequireUser validates a Bearer access JWT and injects Claims into the request context.
// Missing/invalid tokens yield 401 {"error":"..."}.
//
// The token is checked against the user's current row: a deleted user, or a
// token issued before the user's sessions were revoked (password or role
// change), is rejected. Username and Role in the injected Claims come from
// the database, not the token, so a demotion takes effect at once. A token
// tied to a session (sid) also stops once that session is signed out.
func RequireUser(a *Auth) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			raw, ok := bearerToken(r.Header.Get("Authorization"))
			if !ok {
				writeJSONError(w, http.StatusUnauthorized, "missing or invalid authorization")
				return
			}
			claims, err := a.ParseAccessToken(raw, time.Now().UTC())
			if err != nil {
				writeJSONError(w, http.StatusUnauthorized, "invalid or expired token")
				return
			}
			if err := a.checkCurrent(&claims); err != nil {
				if errors.Is(err, errSessionEnded) {
					writeJSONError(w, http.StatusUnauthorized, "invalid or expired token")
					return
				}
				writeJSONError(w, http.StatusInternalServerError, "user lookup failed")
				return
			}
			ctx := context.WithValue(r.Context(), claimsContextKey{}, claims)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// RequireAdmin wraps RequireUser and rejects non-admin roles with 403. The
// role checked is the user's current role from the database.
func RequireAdmin(a *Auth) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return RequireUser(a)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			claims, ok := ClaimsFrom(r.Context())
			if !ok || claims.Role != "admin" {
				writeJSONError(w, http.StatusForbidden, "admin required")
				return
			}
			next.ServeHTTP(w, r)
		}))
	}
}

func bearerToken(header string) (string, bool) {
	const prefix = "Bearer "
	if !strings.HasPrefix(header, prefix) {
		return "", false
	}
	tok := strings.TrimSpace(header[len(prefix):])
	if tok == "" {
		return "", false
	}
	return tok, true
}

func writeJSONError(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
}

// errSessionEnded: the token's user is gone or its sessions were revoked.
var errSessionEnded = errors.New("session ended")

// checkCurrent checks claims against the user's current row and replaces
// Username and Role with the stored values. errSessionEnded if the user no
// longer exists, the token predates the user's last session revoke, or the
// token's session (sid) was signed out.
func (a *Auth) checkCurrent(c *Claims) error {
	u, err := a.Store.UserByID(c.UserID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return errSessionEnded
		}
		return err
	}
	if u.TokenVersion != c.TokenVersion {
		return errSessionEnded
	}
	if c.SessionID != "" {
		// The device was signed out from its user's device list.
		live, err := a.Store.SessionExists(u.ID, c.SessionID)
		if err != nil {
			return err
		}
		if !live {
			return errSessionEnded
		}
	}
	c.Username, c.Role = u.Username, u.Role
	return nil
}

// Authenticate validates a raw access token the way RequireUser does: the
// signature and expiry, then the user's current row (deleted users and
// revoked sessions are rejected; Role is the stored role). For handlers that
// accept a Bearer token outside the middleware.
func (a *Auth) Authenticate(raw string, now time.Time) (Claims, error) {
	claims, err := a.ParseAccessToken(raw, now)
	if err != nil {
		return Claims{}, err
	}
	if err := a.checkCurrent(&claims); err != nil {
		return Claims{}, err
	}
	return claims, nil
}
