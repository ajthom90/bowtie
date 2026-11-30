package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ajthom90/bowtie/server/internal/config"
	"github.com/ajthom90/bowtie/server/internal/store"
)

// TestSmokeAssembledServer starts the full assembly on a random free port,
// hits /healthz and login with the bootstrap admin, then shuts down cleanly.
func TestSmokeAssembledServer(t *testing.T) {
	dataDir := t.TempDir()
	segDir := filepath.Join(dataDir, "segments")
	if err := os.MkdirAll(segDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// Pre-bootstrap admin so we can capture the password (run() logs it but
	// we need it for the login assertion without parsing logs).
	st, err := store.Open(filepath.Join(dataDir, "bowtie.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	adminPW, err := bootstrapAdmin(st)
	if err != nil {
		_ = st.Close()
		t.Fatalf("bootstrapAdmin: %v", err)
	}
	if adminPW == "" {
		_ = st.Close()
		t.Fatal("expected bootstrap password on empty store")
	}
	if err := st.Close(); err != nil {
		t.Fatalf("close bootstrap store: %v", err)
	}

	cfg := config.Config{
		ListenAddr: "127.0.0.1:0",
		DataDir:    dataDir,
		SegmentDir: segDir,
		FFmpegPath: "ffmpeg",
		Encoder:    "auto",
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	addr, shutdown, err := run(ctx, cfg)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	defer shutdown()

	base := "http://" + addr
	client := &http.Client{Timeout: 5 * time.Second}

	// /healthz
	resp, err := client.Get(base + "/healthz")
	if err != nil {
		t.Fatalf("GET /healthz: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("healthz status=%d body=%q", resp.StatusCode, body)
	}
	if string(body) != "ok" {
		t.Fatalf("healthz body=%q, want ok", body)
	}

	// Login with bootstrap admin.
	loginBody, _ := json.Marshal(map[string]string{
		"username": "admin",
		"password": adminPW,
	})
	resp, err = client.Post(base+"/api/v1/auth/login", "application/json", bytes.NewReader(loginBody))
	if err != nil {
		t.Fatalf("POST /auth/login: %v", err)
	}
	body, _ = io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("login status=%d body=%q", resp.StatusCode, body)
	}
	var loginResp struct {
		AccessToken string `json:"accessToken"`
		User        struct {
			Username string `json:"username"`
			Role     string `json:"role"`
		} `json:"user"`
	}
	if err := json.Unmarshal(body, &loginResp); err != nil {
		t.Fatalf("decode login: %v body=%q", err, body)
	}
	if loginResp.AccessToken == "" {
		t.Fatal("login missing accessToken")
	}
	if loginResp.User.Username != "admin" || loginResp.User.Role != "admin" {
		t.Fatalf("login user=%+v", loginResp.User)
	}

	// Clean shutdown should complete without hang.
	done := make(chan struct{})
	go func() {
		shutdown()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(15 * time.Second):
		t.Fatal("shutdown did not complete within 15s")
	}
}

// TestBootstrapAdminIdempotent ensures a second bootstrap leaves the password
// empty (no re-create) and does not wipe the existing admin.
func TestBootstrapAdminIdempotent(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	pw1, err := bootstrapAdmin(st)
	if err != nil {
		t.Fatal(err)
	}
	if pw1 == "" {
		t.Fatal("first bootstrap should return password")
	}
	pw2, err := bootstrapAdmin(st)
	if err != nil {
		t.Fatal(err)
	}
	if pw2 != "" {
		t.Fatalf("second bootstrap returned password %q, want empty", pw2)
	}
	n, err := st.CountUsers()
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("user count=%d, want 1", n)
	}
	u, err := st.UserByUsername("admin")
	if err != nil {
		t.Fatal(err)
	}
	if u.Role != "admin" {
		t.Fatalf("role=%q", u.Role)
	}
	if !strings.HasPrefix(u.PasswordHash, "$argon2id$") {
		t.Fatalf("unexpected hash prefix: %s", u.PasswordHash[:min(20, len(u.PasswordHash))])
	}
}

// BOWTIE_COMSKIP_PATH=off turns detection off even when comskip is on PATH
// (the Docker image has it).
func TestCommercialDetectorOff(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "comskip")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if d := commercialDetector(config.Config{ComskipPath: bin}); d == nil {
		t.Fatal("found binary: want a detector")
	}
	// Even if something named "off" is on PATH.
	dir := t.TempDir()
	for _, n := range []string{"off", "OFF", "none"} {
		if err := os.WriteFile(filepath.Join(dir, n), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir)
	for _, v := range []string{"off", "OFF", "none"} {
		if d := commercialDetector(config.Config{ComskipPath: v}); d != nil {
			t.Fatalf("%q: want detection off", v)
		}
	}
}

func TestHTTPServerTimeouts(t *testing.T) {
	srv := newHTTPServer(http.NewServeMux())
	if srv.ReadHeaderTimeout <= 0 || srv.ReadHeaderTimeout > 30*time.Second {
		t.Errorf("ReadHeaderTimeout = %v, want set and short", srv.ReadHeaderTimeout)
	}
	if srv.IdleTimeout <= 0 {
		t.Errorf("IdleTimeout = %v, want set", srv.IdleTimeout)
	}
	if srv.MaxHeaderBytes <= 0 || srv.MaxHeaderBytes > 1<<20 {
		t.Errorf("MaxHeaderBytes = %d, want set below the 1 MiB default", srv.MaxHeaderBytes)
	}
	// Streams, recordings and backups are long responses.
	if srv.WriteTimeout != 0 || srv.ReadTimeout != 0 {
		t.Errorf("WriteTimeout/ReadTimeout = %v/%v, want 0", srv.WriteTimeout, srv.ReadTimeout)
	}
}
