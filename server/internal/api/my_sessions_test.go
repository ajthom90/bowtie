package api_test

import (
	"encoding/json"
	"net/http"
	"testing"
)

type sessionResp struct {
	ID           string  `json:"id"`
	Name         string  `json:"name"`
	Client       string  `json:"client"`
	IP           string  `json:"ip"`
	SignedInAt   *string `json:"signedInAt"`
	LastActiveAt *string `json:"lastActiveAt"`
	Current      bool    `json:"current"`
}

const (
	uaChromeMac = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
	uaIPhone    = "Mozilla/5.0 (iPhone; CPU iPhone OS 18_1 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.1 Mobile/15E148 Safari/604.1"
)

func loginDevice(t *testing.T, h http.Handler, username, password, ua, deviceName string) loginResp {
	t.Helper()
	body := map[string]string{"username": username, "password": password}
	if deviceName != "" {
		body["deviceName"] = deviceName
	}
	rr := doJSON(t, h, "POST", "/api/v1/auth/login", body, map[string]string{"User-Agent": ua})
	if rr.Code != http.StatusOK {
		t.Fatalf("login %s: %d %s", username, rr.Code, rr.Body.String())
	}
	return decodeLogin(t, rr)
}

func listSessions(t *testing.T, h http.Handler, access string) []sessionResp {
	t.Helper()
	rr := doJSON(t, h, "GET", "/api/v1/me/sessions", nil, bearer(access))
	if rr.Code != http.StatusOK {
		t.Fatalf("list sessions: %d %s", rr.Code, rr.Body.String())
	}
	var out []sessionResp
	if err := json.NewDecoder(rr.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	return out
}

func refreshPair(t *testing.T, h http.Handler, refresh string) (loginResp, int) {
	t.Helper()
	rr := doJSON(t, h, "POST", "/api/v1/auth/refresh", map[string]string{"refreshToken": refresh}, nil)
	if rr.Code != http.StatusOK {
		return loginResp{}, rr.Code
	}
	return decodeLogin(t, rr), rr.Code
}

func TestMySessionsListShowsDevicesAndCurrent(t *testing.T) {
	h, st, _ := testAPI(t)
	seedUser(t, st, "alice", "pw", "viewer")
	seedUser(t, st, "bob", "pw", "viewer")
	mac := loginDevice(t, h, "alice", "pw", uaChromeMac, "")
	phone := loginDevice(t, h, "alice", "pw", uaIPhone, "Alice's phone")
	loginDevice(t, h, "bob", "pw", uaChromeMac, "") // not Alice's

	list := listSessions(t, h, mac.AccessToken)
	if len(list) != 2 {
		t.Fatalf("sessions = %+v, want 2 (Bob's excluded)", list)
	}
	byName := map[string]sessionResp{}
	for _, s := range list {
		byName[s.Name] = s
		if s.ID == "" || s.SignedInAt == nil || s.LastActiveAt == nil || s.IP == "" {
			t.Fatalf("incomplete session %+v", s)
		}
	}
	m, ok := byName["Chrome on Mac"]
	if !ok || !m.Current || m.Client != "Chrome on Mac" {
		t.Fatalf("mac session = %+v (all %+v)", m, list)
	}
	p, ok := byName["Alice's phone"]
	if !ok || p.Current || p.Client != "Safari on iPhone" {
		t.Fatalf("phone session = %+v", p)
	}

	// The phone sees itself as current; refreshing keeps the same session.
	phone2, code := refreshPair(t, h, phone.RefreshToken)
	if code != http.StatusOK {
		t.Fatalf("refresh: %d", code)
	}
	for _, s := range listSessions(t, h, phone2.AccessToken) {
		if s.Current != (s.ID == p.ID) {
			t.Fatalf("after refresh, current flag wrong: %+v (phone id %s)", s, p.ID)
		}
	}
	if n := len(listSessions(t, h, phone2.AccessToken)); n != 2 {
		t.Fatalf("refresh created a new session: %d", n)
	}
}

func TestDeleteMySessionSignsThatDeviceOutAtOnce(t *testing.T) {
	h, st, _ := testAPI(t)
	seedUser(t, st, "alice", "pw", "viewer")
	seedUser(t, st, "bob", "pw", "viewer")
	mac := loginDevice(t, h, "alice", "pw", uaChromeMac, "")
	tv := loginDevice(t, h, "alice", "pw", "Roku/DVP-14.0", "Den TV")
	bob := loginDevice(t, h, "bob", "pw", uaChromeMac, "")

	var tvID string
	for _, s := range listSessions(t, h, mac.AccessToken) {
		if s.Name == "Den TV" {
			tvID = s.ID
		}
	}
	if tvID == "" {
		t.Fatal("TV session not listed")
	}

	// Another user can't sign Alice's TV out.
	if rr := doJSON(t, h, "DELETE", "/api/v1/me/sessions/"+tvID, nil, bearer(bob.AccessToken)); rr.Code != http.StatusNotFound {
		t.Fatalf("bob deleting alice's session: %d, want 404", rr.Code)
	}
	if rr := doJSON(t, h, "GET", "/api/v1/me", nil, bearer(tv.AccessToken)); rr.Code != http.StatusOK {
		t.Fatalf("tv still signed in: %d", rr.Code)
	}

	if rr := doJSON(t, h, "DELETE", "/api/v1/me/sessions/"+tvID, nil, bearer(mac.AccessToken)); rr.Code != http.StatusNoContent {
		t.Fatalf("delete: %d %s", rr.Code, rr.Body.String())
	}
	// Both the TV's access token (no 15-minute grace) and refresh token stop.
	assertSignedOut(t, h, "after device sign-out", tv)
	// Alice's own device and Bob are untouched.
	if rr := doJSON(t, h, "GET", "/api/v1/me", nil, bearer(mac.AccessToken)); rr.Code != http.StatusOK {
		t.Fatalf("mac after deleting tv: %d", rr.Code)
	}
	if rr := doJSON(t, h, "GET", "/api/v1/me", nil, bearer(bob.AccessToken)); rr.Code != http.StatusOK {
		t.Fatalf("bob after deleting alice's tv: %d", rr.Code)
	}
	if rr := doJSON(t, h, "DELETE", "/api/v1/me/sessions/"+tvID, nil, bearer(mac.AccessToken)); rr.Code != http.StatusNotFound {
		t.Fatalf("second delete: %d, want 404", rr.Code)
	}
}

func TestSignOutOthersKeepsCaller(t *testing.T) {
	h, st, _ := testAPI(t)
	seedUser(t, st, "alice", "pw", "admin")
	seedUser(t, st, "bob", "pw", "viewer")
	mac := loginDevice(t, h, "alice", "pw", uaChromeMac, "")
	phone := loginDevice(t, h, "alice", "pw", uaIPhone, "")
	tv := loginDevice(t, h, "alice", "pw", "Roku/DVP-14.0", "Living Room TV")
	bob := loginDevice(t, h, "bob", "pw", uaChromeMac, "")

	rr := doJSON(t, h, "POST", "/api/v1/me/sessions/sign-out-others", nil, bearer(mac.AccessToken))
	if rr.Code != http.StatusOK {
		t.Fatalf("sign out others: %d %s", rr.Code, rr.Body.String())
	}
	out := decodeLogin(t, rr)
	if out.AccessToken == "" || out.RefreshToken != "" || out.User.Username != "alice" {
		t.Fatalf("response = %+v; want a new access token and no refresh token", out)
	}

	assertSignedOut(t, h, "phone", phone)
	assertSignedOut(t, h, "tv", tv)
	// The caller's old access token was replaced; the new one and the old
	// refresh token work.
	if rr := doJSON(t, h, "GET", "/api/v1/me", nil, bearer(mac.AccessToken)); rr.Code != http.StatusUnauthorized {
		t.Fatalf("caller's old access token: %d, want 401", rr.Code)
	}
	list := listSessions(t, h, out.AccessToken)
	if len(list) != 1 || !list[0].Current {
		t.Fatalf("sessions after sign-out-others = %+v", list)
	}
	if _, code := refreshPair(t, h, mac.RefreshToken); code != http.StatusOK {
		t.Fatalf("caller's refresh token: %d", code)
	}
	if rr := doJSON(t, h, "GET", "/api/v1/me", nil, bearer(bob.AccessToken)); rr.Code != http.StatusOK {
		t.Fatalf("bob: %d", rr.Code)
	}
}

func TestChangePasswordKeepsDeviceName(t *testing.T) {
	h, st, _ := testAPI(t)
	seedUser(t, st, "alice", "oldpw", "viewer")
	me := loginDevice(t, h, "alice", "oldpw", uaIPhone, "Alice's phone")
	other := loginDevice(t, h, "alice", "oldpw", uaChromeMac, "")

	rr := doJSON(t, h, "POST", "/api/v1/me/password",
		map[string]string{"currentPassword": "oldpw", "newPassword": "newpw-123"}, map[string]string{
			"Authorization": "Bearer " + me.AccessToken, "User-Agent": uaIPhone,
		})
	if rr.Code != http.StatusOK {
		t.Fatalf("change password: %d %s", rr.Code, rr.Body.String())
	}
	fresh := decodeLogin(t, rr)
	assertSignedOut(t, h, "other device", other)
	list := listSessions(t, h, fresh.AccessToken)
	if len(list) != 1 || list[0].Name != "Alice's phone" || !list[0].Current {
		t.Fatalf("sessions after password change = %+v", list)
	}
}

func TestDeviceLookupShowsRequester(t *testing.T) {
	h, st, _ := testAPI(t)
	seedUser(t, st, "alice", "pw", "viewer")
	me := loginDevice(t, h, "alice", "pw", uaChromeMac, "")

	rr := doJSON(t, h, "POST", "/api/v1/auth/device", map[string]string{"deviceName": "  Living   Room TV "}, nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("start: %d", rr.Code)
	}
	var start struct {
		DeviceCode string `json:"deviceCode"`
		UserCode   string `json:"userCode"`
	}
	if err := json.NewDecoder(rr.Body).Decode(&start); err != nil {
		t.Fatal(err)
	}
	rr = doJSON(t, h, "GET", "/api/v1/auth/device/"+start.UserCode, nil, bearer(me.AccessToken))
	if rr.Code != http.StatusOK {
		t.Fatalf("lookup: %d", rr.Code)
	}
	var look struct {
		DeviceName  string `json:"deviceName"`
		RequestIP   string `json:"requestIp"`
		RequestedAt string `json:"requestedAt"`
		AgeSeconds  *int   `json:"ageSeconds"`
		SameIP      *bool  `json:"sameIp"`
	}
	if err := json.NewDecoder(rr.Body).Decode(&look); err != nil {
		t.Fatal(err)
	}
	// httptest requests all come from 192.0.2.1.
	if look.DeviceName != "Living Room TV" || look.RequestIP != "192.0.2.1" || look.RequestedAt == "" ||
		look.AgeSeconds == nil || *look.AgeSeconds > 5 || look.SameIP == nil || !*look.SameIP {
		t.Fatalf("lookup = %+v", look)
	}

	// Approved, the TV shows up in the device list under its own name.
	if rr := doJSON(t, h, "POST", "/api/v1/auth/device/approve", map[string]string{"userCode": start.UserCode}, bearer(me.AccessToken)); rr.Code != http.StatusNoContent {
		t.Fatalf("approve: %d", rr.Code)
	}
	rr = doJSON(t, h, "POST", "/api/v1/auth/device/token", map[string]string{"deviceCode": start.DeviceCode}, map[string]string{"User-Agent": "Roku/DVP-14.0"})
	if rr.Code != http.StatusOK {
		t.Fatalf("token: %d %s", rr.Code, rr.Body.String())
	}
	found := false
	for _, s := range listSessions(t, h, me.AccessToken) {
		if s.Name == "Living Room TV" && s.Client == "Roku" && !s.Current {
			found = true
		}
	}
	if !found {
		t.Fatalf("TV not in device list: %+v", listSessions(t, h, me.AccessToken))
	}
}
