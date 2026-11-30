package api

import (
	"database/sql"
	"errors"
	"net/http"
	"time"

	"github.com/ajthom90/bowtie/server/internal/auth"
	"github.com/ajthom90/bowtie/server/internal/store"
)

type userJSON struct {
	ID         int64  `json:"id"`
	Username   string `json:"username"`
	Role       string `json:"role"`
	MaxQuality string `json:"maxQuality"`
	MaxStreams int    `json:"maxStreams"`
	MaxTuners  int    `json:"maxTuners"`
	parentalJSON
}

type tokenPairJSON struct {
	AccessToken  string   `json:"accessToken"`
	RefreshToken string   `json:"refreshToken"`
	User         userJSON `json:"user"`
}

func userToJSON(u store.User) userJSON {
	return userJSON{
		ID:           u.ID,
		Username:     u.Username,
		Role:         u.Role,
		MaxQuality:   u.MaxQuality,
		MaxStreams:   u.MaxStreams,
		MaxTuners:    u.MaxTuners,
		parentalJSON: parentalToJSON(u),
	}
}

// issueTokens signs in a new device session for u and writes the token pair.
func (s *Server) issueTokens(w http.ResponseWriter, u store.User, dev auth.DeviceInfo, now time.Time) {
	refresh, sid, err := s.deps.Auth.NewSession(u.ID, dev, now)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to issue refresh token")
		return
	}
	access, err := s.deps.Auth.NewSessionAccessToken(u, sid, now)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to issue access token")
		return
	}
	writeJSON(w, http.StatusOK, tokenPairJSON{
		AccessToken:  access,
		RefreshToken: refresh,
		User:         userToJSON(u),
	})
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
		// DeviceName optionally names this device in the user's list of
		// signed-in devices; by default it is named after its user agent.
		DeviceName string `json:"deviceName"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if req.Username == "" || req.Password == "" {
		writeError(w, http.StatusBadRequest, "username and password required")
		return
	}

	u, err := s.deps.Store.UserByUsername(req.Username)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusUnauthorized, "invalid credentials")
			return
		}
		writeError(w, http.StatusInternalServerError, "lookup failed")
		return
	}
	ok, err := auth.VerifyPassword(req.Password, u.PasswordHash)
	if err != nil || !ok {
		writeError(w, http.StatusUnauthorized, "invalid credentials")
		return
	}
	s.issueTokens(w, u, deviceInfo(r, req.DeviceName), time.Now().UTC())
}

func (s *Server) handleRefresh(w http.ResponseWriter, r *http.Request) {
	var req struct {
		RefreshToken string `json:"refreshToken"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if req.RefreshToken == "" {
		writeError(w, http.StatusBadRequest, "refreshToken required")
		return
	}

	now := time.Now().UTC()
	dev := deviceInfo(r, "")
	rot, err := s.deps.Auth.RotateSession(req.RefreshToken, now, dev)
	if err != nil {
		writeError(w, http.StatusUnauthorized, "invalid or expired refresh token")
		return
	}
	u, newRaw := rot.User, rot.NewRaw
	access, err := s.deps.Auth.NewSessionAccessToken(u, rot.SessionID, now)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to issue access token")
		return
	}
	writeJSON(w, http.StatusOK, tokenPairJSON{
		AccessToken:  access,
		RefreshToken: newRaw,
		User:         userToJSON(u),
	})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	var req struct {
		RefreshToken string `json:"refreshToken"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if req.RefreshToken == "" {
		writeError(w, http.StatusBadRequest, "refreshToken required")
		return
	}
	// Revoke is idempotent (no error if already gone).
	_ = s.deps.Auth.Revoke(req.RefreshToken)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	claims, ok := auth.ClaimsFrom(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	u, err := s.deps.Store.UserByID(claims.UserID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusUnauthorized, "user not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "lookup failed")
		return
	}
	writeJSON(w, http.StatusOK, userToJSON(u))
}

func (s *Server) handleChangePassword(w http.ResponseWriter, r *http.Request) {
	claims, ok := auth.ClaimsFrom(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	var req struct {
		CurrentPassword string `json:"currentPassword"`
		NewPassword     string `json:"newPassword"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if req.CurrentPassword == "" || req.NewPassword == "" {
		writeError(w, http.StatusBadRequest, "currentPassword and newPassword required")
		return
	}

	u, err := s.deps.Store.UserByID(claims.UserID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusUnauthorized, "user not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "lookup failed")
		return
	}
	ok, err = auth.VerifyPassword(req.CurrentPassword, u.PasswordHash)
	if err != nil || !ok {
		writeError(w, http.StatusForbidden, "current password is incorrect")
		return
	}
	hash, err := auth.HashPassword(req.NewPassword)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to hash password")
		return
	}
	// The new session keeps this device's name in the device list.
	name := s.sessionName(u.ID, claims.SessionID)
	// UpdatePassword also ends every session of this user, this one included.
	if err := s.deps.Store.UpdatePassword(u.ID, hash); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to update password")
		return
	}
	// Keep the device that made the change signed in: hand it a fresh pair,
	// the same shape as login. Older clients that ignore the body are signed
	// out on their next request and sign in again with the new password.
	u, err = s.deps.Store.UserByID(u.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "lookup failed")
		return
	}
	s.issueTokens(w, u, deviceInfo(r, name), time.Now().UTC())
}
