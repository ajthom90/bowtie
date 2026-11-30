package api

import (
	"database/sql"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/ajthom90/bowtie/server/internal/auth"
)

// Signed-in devices: each refresh token belongs to a session the user can
// see under Account and sign out.

const maxDeviceNameLen = 60

type sessionJSON struct {
	ID string `json:"id"`
	// Name is what the device called itself (quick sign-in) or a summary of
	// its browser or app ("Chrome on Mac"); "" when nothing is known.
	Name         string     `json:"name"`
	Client       string     `json:"client"`
	IP           string     `json:"ip"`
	SignedInAt   *time.Time `json:"signedInAt"`
	LastActiveAt *time.Time `json:"lastActiveAt"`
	Current      bool       `json:"current"`
}

func optionalTime(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

func cleanDeviceName(name string) string {
	name = strings.Join(strings.Fields(name), " ")
	if r := []rune(name); len(r) > maxDeviceNameLen {
		name = string(r[:maxDeviceNameLen])
	}
	return name
}

// deviceInfo describes the device making r, named name (or after its user
// agent when name is empty).
func deviceInfo(r *http.Request, name string) auth.DeviceInfo {
	ua := r.UserAgent()
	if len(ua) > 512 {
		ua = ua[:512]
	}
	return auth.DeviceInfo{Name: cleanDeviceName(name), UserAgent: ua, IP: clientIP(r)}
}

// handleListMySessions serves GET /api/v1/me/sessions.
func (s *Server) handleListMySessions(w http.ResponseWriter, r *http.Request) {
	claims, _ := auth.ClaimsFrom(r.Context())
	list, err := s.deps.Store.ListSessions(claims.UserID, time.Now().UTC())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to list devices")
		return
	}
	out := make([]sessionJSON, 0, len(list))
	for _, x := range list {
		client := describeUserAgent(x.UserAgent)
		name := x.DeviceName
		if name == "" {
			name = client
		}
		out = append(out, sessionJSON{
			ID:           x.ID,
			Name:         name,
			Client:       client,
			IP:           x.IP,
			SignedInAt:   optionalTime(x.CreatedAt),
			LastActiveAt: optionalTime(x.LastUsedAt),
			Current:      x.ID == claims.SessionID,
		})
	}
	writeJSON(w, http.StatusOK, out)
}

// handleDeleteMySession serves DELETE /api/v1/me/sessions/{id}: signs that
// device out. Its access token stops working at once.
func (s *Server) handleDeleteMySession(w http.ResponseWriter, r *http.Request) {
	claims, _ := auth.ClaimsFrom(r.Context())
	ok, err := s.deps.Store.DeleteSession(claims.UserID, r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to sign out device")
		return
	}
	if !ok {
		writeError(w, http.StatusNotFound, "device not found")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type signOutOthersJSON struct {
	AccessToken string `json:"accessToken"`
	// RefreshToken is set only when the caller's own session could not be
	// identified (a token from before sessions were tracked) and so was
	// replaced too; otherwise the caller keeps its refresh token.
	RefreshToken string   `json:"refreshToken,omitempty"`
	User         userJSON `json:"user"`
}

// handleSignOutOthers serves POST /api/v1/me/sessions/sign-out-others: every
// other device is signed out, and every access token stops working, so the
// caller gets a new access token for its own session.
func (s *Server) handleSignOutOthers(w http.ResponseWriter, r *http.Request) {
	claims, _ := auth.ClaimsFrom(r.Context())
	now := time.Now().UTC()
	sid := claims.SessionID
	if sid != "" {
		if live, err := s.deps.Store.SessionExists(claims.UserID, sid); err != nil || !live {
			sid = ""
		}
	}
	var err error
	if sid != "" {
		err = s.deps.Store.RevokeOtherSessions(claims.UserID, sid)
	} else {
		err = s.deps.Store.RevokeSessions(claims.UserID)
	}
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusUnauthorized, "user not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to sign out devices")
		return
	}
	u, err := s.deps.Store.UserByID(claims.UserID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "lookup failed")
		return
	}
	var refresh string
	if sid == "" {
		refresh, sid, err = s.deps.Auth.NewSession(u.ID, deviceInfo(r, ""), now)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "failed to issue refresh token")
			return
		}
	}
	access, err := s.deps.Auth.NewSessionAccessToken(u, sid, now)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to issue access token")
		return
	}
	writeJSON(w, http.StatusOK, signOutOthersJSON{AccessToken: access, RefreshToken: refresh, User: userToJSON(u)})
}

// sessionName is the stored name of the user's session sid, or "".
func (s *Server) sessionName(userID int64, sid string) string {
	if sid == "" {
		return ""
	}
	list, err := s.deps.Store.ListSessions(userID, time.Now().UTC())
	if err != nil {
		return ""
	}
	for _, x := range list {
		if x.ID == sid {
			return x.DeviceName
		}
	}
	return ""
}

// describeUserAgent turns a User-Agent into a short label such as
// "Chrome on Mac" or "Android app"; "" when it is not recognised.
func describeUserAgent(ua string) string {
	if ua == "" {
		return ""
	}
	has := func(sub string) bool { return strings.Contains(ua, sub) }
	switch {
	case has("Roku"):
		return "Roku"
	case has("Xbox"):
		return "Xbox"
	case strings.HasPrefix(ua, "okhttp/") || has("Dalvik/"):
		return "Android app"
	case has("CFNetwork/") && !has("Mozilla/"):
		return "Apple app"
	}
	var browser string
	switch {
	case has("Edg/") || has("Edge/"):
		browser = "Edge"
	case has("OPR/"):
		browser = "Opera"
	case has("SamsungBrowser/"):
		browser = "Samsung Internet"
	case has("Firefox/") || has("FxiOS/"):
		browser = "Firefox"
	case has("CriOS/") || has("Chrome/"):
		browser = "Chrome"
	case has("Safari/") && has("Version/"):
		browser = "Safari"
	}
	var os string
	switch {
	case has("iPhone"):
		os = "iPhone"
	case has("iPad"):
		os = "iPad"
	case has("Android"):
		os = "Android"
	case has("CrOS"):
		os = "ChromeOS"
	case has("Windows"):
		os = "Windows"
	case has("Macintosh") || has("Mac OS X"):
		os = "Mac"
	case has("Linux"):
		os = "Linux"
	}
	switch {
	case browser != "" && os != "":
		return browser + " on " + os
	case browser != "":
		return browser
	case os != "":
		return os
	}
	return ""
}
