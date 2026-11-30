package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/ajthom90/bowtie/server/internal/store"
)

const (
	accessTokenTTL  = 15 * time.Minute
	refreshTokenTTL = 30 * 24 * time.Hour
	refreshRawBytes = 32
)

// Auth issues and validates access/refresh tokens.
type Auth struct {
	Secret []byte
	Store  *store.Store

	// Recently rotated refresh tokens (hash → result), so a repeat refresh
	// within refreshReuseWindow gets the same new token instead of a 401.
	mu      sync.Mutex
	rotated map[string]rotation
}

type rotation struct {
	user      store.User
	newRaw    string
	sessionID string
	at        time.Time
}

// DeviceInfo describes the device a session is for, shown in its list of
// signed-in devices.
type DeviceInfo struct {
	Name      string
	UserAgent string
	IP        string
}

// refreshReuseWindow: two tabs (or an app waking twice) refreshing with the
// same token moments apart must not sign the user out.
const refreshReuseWindow = 30 * time.Second

// Claims are the identity fields carried by an access JWT.
type Claims struct {
	UserID   int64
	Username string
	Role     string
	// TokenVersion is the user's token_version when the token was issued.
	// Tokens from before this claim existed parse as 0, the column default.
	TokenVersion int64
	// SessionID is the signed-in device the token was issued to ("" for
	// tokens from before sessions were tracked). Signing that device out
	// stops the token at once.
	SessionID string
}

type accessClaims struct {
	Username     string `json:"username"`
	Role         string `json:"role"`
	TokenVersion int64  `json:"tv,omitempty"`
	SessionID    string `json:"sid,omitempty"`
	jwt.RegisteredClaims
}

// NewAccessToken issues an HS256 JWT for u with no session, expiring at
// now+15m. Claims: sub (userID as string), "username", "role", "tv" (token
// version).
func (a *Auth) NewAccessToken(u store.User, now time.Time) (string, error) {
	return a.NewSessionAccessToken(u, "", now)
}

// NewSessionAccessToken is NewAccessToken for the signed-in device
// sessionID (claim "sid").
func (a *Auth) NewSessionAccessToken(u store.User, sessionID string, now time.Time) (string, error) {
	if len(a.Secret) == 0 {
		return "", errors.New("auth: empty JWT secret")
	}
	claims := accessClaims{
		Username:     u.Username,
		Role:         u.Role,
		TokenVersion: u.TokenVersion,
		SessionID:    sessionID,
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   strconv.FormatInt(u.ID, 10),
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(accessTokenTTL)),
		},
	}
	tok := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	return tok.SignedString(a.Secret)
}

// ParseAccessToken validates tok at the given now and returns claims.
func (a *Auth) ParseAccessToken(tok string, now time.Time) (Claims, error) {
	if len(a.Secret) == 0 {
		return Claims{}, errors.New("auth: empty JWT secret")
	}
	parsed, err := jwt.ParseWithClaims(
		tok,
		&accessClaims{},
		func(t *jwt.Token) (any, error) {
			if t.Method != jwt.SigningMethodHS256 {
				return nil, fmt.Errorf("unexpected signing method %v", t.Header["alg"])
			}
			return a.Secret, nil
		},
		jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
		jwt.WithTimeFunc(func() time.Time { return now }),
	)
	if err != nil {
		return Claims{}, err
	}
	ac, ok := parsed.Claims.(*accessClaims)
	if !ok || !parsed.Valid {
		return Claims{}, errors.New("invalid access token")
	}
	uid, err := strconv.ParseInt(ac.Subject, 10, 64)
	if err != nil {
		return Claims{}, fmt.Errorf("invalid subject: %w", err)
	}
	return Claims{
		UserID:       uid,
		Username:     ac.Username,
		Role:         ac.Role,
		TokenVersion: ac.TokenVersion,
		SessionID:    ac.SessionID,
	}, nil
}

// NewRefreshToken starts a session for userID with no device details and
// returns its raw refresh token. See NewSession.
func (a *Auth) NewRefreshToken(userID int64, now time.Time) (string, error) {
	raw, _, err := a.NewSession(userID, DeviceInfo{}, now)
	return raw, err
}

// NewSession signs in a new device: it creates a raw base64url refresh token
// (32 random bytes), stores its SHA-256 hex hash with expiry now+30d under a
// new session id, and returns the raw token and the session id.
func (a *Auth) NewSession(userID int64, dev DeviceInfo, now time.Time) (raw, sessionID string, err error) {
	raw, hash, err := newRawToken()
	if err != nil {
		return "", "", err
	}
	sid, err := newSessionID()
	if err != nil {
		return "", "", err
	}
	err = a.Store.SaveRefreshToken(store.RefreshToken{
		UserID:     userID,
		TokenHash:  hash,
		ExpiresAt:  now.Add(refreshTokenTTL),
		SessionID:  sid,
		DeviceName: dev.Name,
		UserAgent:  dev.UserAgent,
		IP:         dev.IP,
		CreatedAt:  now,
		LastUsedAt: now,
	})
	if err != nil {
		return "", "", err
	}
	return raw, sid, nil
}

func newRawToken() (raw, hash string, err error) {
	rawBytes := make([]byte, refreshRawBytes)
	if _, err := rand.Read(rawBytes); err != nil {
		return "", "", fmt.Errorf("generate refresh token: %w", err)
	}
	raw = base64.RawURLEncoding.EncodeToString(rawBytes)
	return raw, hashRefreshToken(raw), nil
}

func newSessionID() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("generate session id: %w", err)
	}
	return hex.EncodeToString(b), nil
}

// Rotation is the result of a refresh: the user, the new raw refresh token
// and the session it belongs to.
type Rotation struct {
	User      store.User
	NewRaw    string
	SessionID string
}

// Rotate validates raw, deletes it, and issues a new refresh token.
// Returns the user and new raw token, or an error if unknown/expired.
func (a *Auth) Rotate(raw string, now time.Time) (store.User, string, error) {
	r, err := a.RotateSession(raw, now, DeviceInfo{})
	return r.User, r.NewRaw, err
}

// RotateSession validates raw and replaces it with a new refresh token in
// the same session, recording now as the session's last use (and dev's user
// agent and IP when set).
//
// A repeat of the same old token within refreshReuseWindow returns the same
// user and new token (the first rotation's result).
func (a *Auth) RotateSession(raw string, now time.Time, dev DeviceInfo) (Rotation, error) {
	hash := hashRefreshToken(raw)
	a.mu.Lock()
	defer a.mu.Unlock()
	for h, r := range a.rotated {
		if now.Sub(r.at) > refreshReuseWindow {
			delete(a.rotated, h)
		}
	}
	if r, ok := a.rotated[hash]; ok && now.Sub(r.at) <= refreshReuseWindow {
		// Only while the token it was swapped for is still live (not signed
		// out), and for a user who still exists.
		if _, err := a.Store.RefreshTokenByHash(hashRefreshToken(r.newRaw)); err != nil {
			delete(a.rotated, hash)
			return Rotation{}, errors.New("refresh token revoked")
		}
		u, err := a.Store.UserByID(r.user.ID)
		if err != nil {
			delete(a.rotated, hash)
			return Rotation{}, err
		}
		return Rotation{User: u, NewRaw: r.newRaw, SessionID: r.sessionID}, nil
	}
	tok, err := a.Store.RefreshTokenByHash(hash)
	if err != nil {
		return Rotation{}, err
	}
	if !tok.ExpiresAt.After(now) {
		_ = a.Store.DeleteRefreshToken(hash)
		return Rotation{}, errors.New("refresh token expired")
	}
	u, err := a.Store.UserByID(tok.UserID)
	if err != nil {
		return Rotation{}, err
	}
	newRaw, newHash, err := newRawToken()
	if err != nil {
		return Rotation{}, err
	}
	next := tok
	next.ID = 0
	next.TokenHash = newHash
	next.ExpiresAt = now.Add(refreshTokenTTL)
	next.LastUsedAt = now
	if dev.UserAgent != "" {
		next.UserAgent = dev.UserAgent
	}
	if dev.IP != "" {
		next.IP = dev.IP
	}
	if next.SessionID == "" { // not expected after migration 0012
		if next.SessionID, err = newSessionID(); err != nil {
			return Rotation{}, err
		}
	}
	if err := a.Store.RotateRefreshToken(hash, next); err != nil {
		return Rotation{}, err
	}
	if a.rotated == nil {
		a.rotated = map[string]rotation{}
	}
	a.rotated[hash] = rotation{user: u, newRaw: newRaw, sessionID: next.SessionID, at: now}
	return Rotation{User: u, NewRaw: newRaw, SessionID: next.SessionID}, nil
}

// Revoke deletes the stored refresh token for raw (no error if already gone).
func (a *Auth) Revoke(raw string) error {
	return a.Store.DeleteRefreshToken(hashRefreshToken(raw))
}

func hashRefreshToken(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}
