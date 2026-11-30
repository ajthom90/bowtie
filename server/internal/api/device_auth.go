package api

import (
	"crypto/rand"
	"encoding/base64"
	"math/big"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/ajthom90/bowtie/server/internal/auth"
	qrcode "github.com/skip2/go-qrcode"
)

// Quick sign-in for TV apps (device authorization): the TV shows a QR code
// and a short code; a signed-in phone or browser approves it at /link; the
// TV polls for its tokens.

const (
	deviceAuthTTL      = 10 * time.Minute
	deviceAuthInterval = 2 // seconds between polls
	maxPendingDevices  = 1000
	userCodeAlphabet   = "BCDFGHJKLMNPQRSTVWXZ23456789" // no vowels or look-alikes
)

type pendingDevice struct {
	userCode   string // 8 chars, no dash
	deviceName string
	expires    time.Time
	started    time.Time
	ip         string // address that started the sign-in
	userID     int64  // set when approved
}

type deviceAuths struct {
	mu       sync.Mutex
	byDevice map[string]*pendingDevice // deviceCode → pending
	starts   map[string][]time.Time    // client IP → recent sign-in starts
}

// maxStartsPerClient sign-in starts per client IP per deviceAuthTTL.
const maxStartsPerClient = 10

func newDeviceAuths() *deviceAuths {
	return &deviceAuths{byDevice: map[string]*pendingDevice{}, starts: map[string][]time.Time{}}
}

// allowStartLocked records a start from ip and reports whether it is within
// the per-client limit.
func (d *deviceAuths) allowStartLocked(ip string, now time.Time) bool {
	recent := d.starts[ip][:0]
	for _, t := range d.starts[ip] {
		if now.Sub(t) < deviceAuthTTL {
			recent = append(recent, t)
		}
	}
	if len(recent) >= maxStartsPerClient {
		d.starts[ip] = recent
		return false
	}
	d.starts[ip] = append(recent, now)
	for k, ts := range d.starts { // forget idle clients
		if len(ts) == 0 || now.Sub(ts[len(ts)-1]) >= deviceAuthTTL {
			delete(d.starts, k)
		}
	}
	return true
}

func (d *deviceAuths) pruneLocked(now time.Time) {
	for k, p := range d.byDevice {
		if now.After(p.expires) {
			delete(d.byDevice, k)
		}
	}
}

func (d *deviceAuths) byUserCodeLocked(code string) (string, *pendingDevice) {
	for k, p := range d.byDevice {
		if p.userCode == code {
			return k, p
		}
	}
	return "", nil
}

func normalizeUserCode(s string) string {
	var b strings.Builder
	for _, r := range strings.ToUpper(s) {
		if (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func randomUserCode() (string, error) {
	var b strings.Builder
	for i := 0; i < 8; i++ {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(userCodeAlphabet))))
		if err != nil {
			return "", err
		}
		b.WriteByte(userCodeAlphabet[n.Int64()])
	}
	return b.String(), nil
}

// handleDeviceStart serves POST /api/v1/auth/device (no auth).
func (s *Server) handleDeviceStart(w http.ResponseWriter, r *http.Request) {
	var req struct {
		DeviceName string `json:"deviceName"`
	}
	_ = decodeJSON(r, &req)
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to start sign-in")
		return
	}
	deviceCode := base64.RawURLEncoding.EncodeToString(raw)
	now := time.Now()
	d := s.devices
	d.mu.Lock()
	d.pruneLocked(now)
	if !d.allowStartLocked(clientIP(r), now) {
		d.mu.Unlock()
		writeError(w, http.StatusTooManyRequests, "too many sign-ins from this device; try again in a few minutes")
		return
	}
	if len(d.byDevice) >= maxPendingDevices {
		d.mu.Unlock()
		writeError(w, http.StatusTooManyRequests, "too many sign-ins in progress; try again shortly")
		return
	}
	code := ""
	for code == "" {
		c, err := randomUserCode()
		if err != nil {
			d.mu.Unlock()
			writeError(w, http.StatusInternalServerError, "failed to start sign-in")
			return
		}
		if _, taken := d.byUserCodeLocked(c); taken == nil {
			code = c
		}
	}
	name := cleanDeviceName(req.DeviceName)
	d.byDevice[deviceCode] = &pendingDevice{
		userCode: code, deviceName: name, expires: now.Add(deviceAuthTTL),
		started: now, ip: clientIP(r),
	}
	d.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{
		"deviceCode": deviceCode,
		"userCode":   code[:4] + "-" + code[4:],
		"verifyUrl":  baseURL(r) + "/link?code=" + code,
		"qrUrl":      "/api/v1/auth/device/qr/" + code + ".png",
		"expiresIn":  int(deviceAuthTTL / time.Second),
		"interval":   deviceAuthInterval,
	})
}

// handleDeviceLookup serves GET /api/v1/auth/device/{userCode} (signed in):
// what is asking to sign in, so the approver can confirm. The name is the
// device's own claim; the address it asked from and how long ago are facts,
// shown so a code sent by someone else stands out.
func (s *Server) handleDeviceLookup(w http.ResponseWriter, r *http.Request) {
	code := normalizeUserCode(r.PathValue("userCode"))
	now := time.Now()
	d := s.devices
	d.mu.Lock()
	d.pruneLocked(now)
	_, p := d.byUserCodeLocked(code)
	var name, ip string
	var started time.Time
	if p != nil {
		name, ip, started = p.deviceName, p.ip, p.started
	}
	d.mu.Unlock()
	if p == nil {
		writeError(w, http.StatusNotFound, "that code has expired or doesn't exist")
		return
	}
	age := int(now.Sub(started) / time.Second)
	if age < 0 {
		age = 0
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"deviceName":  name,
		"requestIp":   ip,
		"requestedAt": started.UTC().Format(time.RFC3339),
		"ageSeconds":  age,
		"sameIp":      ip == clientIP(r),
	})
}

// handleDeviceApprove serves POST /api/v1/auth/device/approve (signed in):
// the device signs in as the approver.
func (s *Server) handleDeviceApprove(w http.ResponseWriter, r *http.Request) {
	claims, _ := auth.ClaimsFrom(r.Context())
	var req struct {
		UserCode string `json:"userCode"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	d := s.devices
	d.mu.Lock()
	d.pruneLocked(time.Now())
	_, p := d.byUserCodeLocked(normalizeUserCode(req.UserCode))
	if p != nil {
		p.userID = claims.UserID
	}
	d.mu.Unlock()
	if p == nil {
		writeError(w, http.StatusNotFound, "that code has expired or doesn't exist")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleDeviceToken serves POST /api/v1/auth/device/token (the device's
// poll): 428 authorization_pending until approved, then the token pair once;
// 410 when expired, used or unknown.
func (s *Server) handleDeviceToken(w http.ResponseWriter, r *http.Request) {
	var req struct {
		DeviceCode string `json:"deviceCode"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	now := time.Now()
	d := s.devices
	d.mu.Lock()
	d.pruneLocked(now)
	p, ok := d.byDevice[req.DeviceCode]
	approved := ok && p.userID != 0
	var userID int64
	var name string
	if approved {
		userID, name = p.userID, p.deviceName
		delete(d.byDevice, req.DeviceCode) // one use
	}
	d.mu.Unlock()
	switch {
	case !ok:
		writeJSON(w, http.StatusGone, map[string]string{"error": "expired_token"})
	case !approved:
		writeJSON(w, http.StatusPreconditionRequired, map[string]string{"error": "authorization_pending"})
	default:
		u, err := s.deps.Store.UserByID(userID)
		if err != nil {
			writeJSON(w, http.StatusGone, map[string]string{"error": "expired_token"})
			return
		}
		s.issueTokens(w, u, deviceInfo(r, name), now.UTC())
	}
}

// handleDeviceQR serves GET /api/v1/auth/device/qr/{file} ("<userCode>.png"):
// the verify URL as a QR code, so TV apps can show it as a plain image.
func (s *Server) handleDeviceQR(w http.ResponseWriter, r *http.Request) {
	code := normalizeUserCode(strings.TrimSuffix(r.PathValue("file"), ".png"))
	d := s.devices
	d.mu.Lock()
	d.pruneLocked(time.Now())
	_, p := d.byUserCodeLocked(code)
	d.mu.Unlock()
	if p == nil {
		writeError(w, http.StatusNotFound, "that code has expired or doesn't exist")
		return
	}
	png, err := qrcode.Encode(baseURL(r)+"/link?code="+code, qrcode.Medium, 512)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to draw the code")
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(png)
}

// clientIP is the request's remote address without the port.
func clientIP(r *http.Request) string {
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		return host
	}
	return r.RemoteAddr
}
