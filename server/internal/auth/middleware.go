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
			u, err := a.Store.UserByID(claims.UserID)
			if err != nil {
				if errors.Is(err, sql.ErrNoRows) {
					writeJSONError(w, http.StatusUnauthorized, "invalid or expired token")
					return
				}
				writeJSONError(w, http.StatusInternalServerError, "user lookup failed")
				return
			}
			if u.TokenVersion != claims.TokenVersion {
				writeJSONError(w, http.StatusUnauthorized, "invalid or expired token")
				return
			}
			if claims.SessionID != "" {
				// The device was signed out from its user's device list.
				live, err := a.Store.SessionExists(u.ID, claims.SessionID)
				if err != nil {
					writeJSONError(w, http.StatusInternalServerError, "session lookup failed")
					return
				}
				if !live {
					writeJSONError(w, http.StatusUnauthorized, "invalid or expired token")
					return
				}
			}
			claims.Username, claims.Role = u.Username, u.Role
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
