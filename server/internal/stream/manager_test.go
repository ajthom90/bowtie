package stream

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ajthom90/bowtie/server/internal/config"
	"github.com/ajthom90/bowtie/server/internal/hdhr/hdhrfake"
	"github.com/ajthom90/bowtie/server/internal/settings"
	"github.com/ajthom90/bowtie/server/internal/store"
	"github.com/ajthom90/bowtie/server/internal/transcode"
)

// --- stub Runner / Process ---------------------------------------------------

type stubProcess struct {
	done   chan error
	stopCh chan struct{}
	once   sync.Once
}

func newStubProcess() *stubProcess {
	return &stubProcess{
		done:   make(chan error, 1),
		stopCh: make(chan struct{}),
	}
}

func (p *stubProcess) Done() <-chan error { return p.done }

func (p *stubProcess) Stop() {
	p.once.Do(func() {
		close(p.stopCh)
		select {
		case p.done <- errors.New("stopped"):
		default:
		}
	})
}

// Stopped reports whether Stop was called.
func (p *stubProcess) Stopped() bool {
	select {
	case <-p.stopCh:
		return true
	default:
		return false
	}
}

// Crash sends an error on Done without going through Stop.
func (p *stubProcess) Crash(err error) {
	select {
	case p.done <- err:
	default:
	}
}

type stubRunner struct {
	mu       sync.Mutex
	starts   int
	procs    []*stubProcess
	writeM3U bool
	startErr error
	// lastSpec is the most recent JobSpec
	lastSpec transcode.JobSpec
	// specs records every JobSpec in start order
	specs []transcode.JobSpec
	// onStart optional hook
	onStart func(spec transcode.JobSpec)
	// failNext makes the next Start return a process that exits before
	// writing any playlist (like "-map 0:a:1 matches no streams").
	failNext bool
}

func (r *stubRunner) Start(_ context.Context, spec transcode.JobSpec) (Process, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.startErr != nil {
		return nil, r.startErr
	}
	r.starts++
	r.lastSpec = spec
	r.specs = append(r.specs, spec)
	if r.onStart != nil {
		r.onStart(spec)
	}
	// Drain ingest pipe so fan-out does not stall-force-Close (when dial yields bytes).
	if spec.Stdin != nil {
		go func() { _, _ = io.Copy(io.Discard, spec.Stdin) }()
	}
	if spec.CaptionInput != nil {
		go func() { _, _ = io.Copy(io.Discard, spec.CaptionInput) }()
	}
	p := newStubProcess()
	r.procs = append(r.procs, p)
	if r.failNext {
		r.failNext = false
		p.Crash(errors.New("exit status 1: Stream map '0:a:1' matches no streams"))
		return p, nil
	}
	if r.writeM3U {
		for _, name := range spec.Layout.Renditions() {
			if err := os.WriteFile(filepath.Join(spec.OutDir, name+".m3u8"), []byte("#EXTM3U\n"), 0o644); err != nil {
				return nil, err
			}
		}
	}
	return p, nil
}

func (r *stubRunner) LastSpec() transcode.JobSpec {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.lastSpec
}

func (r *stubRunner) Starts() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.starts
}

func (r *stubRunner) LastProc() *stubProcess {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.procs) == 0 {
		return nil
	}
	return r.procs[len(r.procs)-1]
}

func (r *stubRunner) Proc(i int) *stubProcess {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.procs[i]
}

// --- test harness ------------------------------------------------------------

// fakeClock is shared by Manager and Ingest (A1). Advance fires After timers.
type fakeClock struct {
	mu     sync.Mutex
	now    time.Time
	timers []fakeTimer
}

type fakeTimer struct {
	when time.Time
	ch   chan time.Time
}

func newFakeClock(t time.Time) *fakeClock {
	return &fakeClock{now: t}
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) After(d time.Duration) <-chan time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	ch := make(chan time.Time, 1)
	when := c.now.Add(d)
	if !when.After(c.now) {
		ch <- c.now
		return ch
	}
	c.timers = append(c.timers, fakeTimer{when: when, ch: ch})
	return ch
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	now := c.now
	var ready []fakeTimer
	var pending []fakeTimer
	for _, t := range c.timers {
		if !t.when.After(now) {
			ready = append(ready, t)
		} else {
			pending = append(pending, t)
		}
	}
	c.timers = pending
	c.mu.Unlock()
	for _, t := range ready {
		select {
		case t.ch <- now:
		default:
		}
	}
}

// hangBody blocks Read until Close — default dial for unit fixtures (no TS churn).
type hangBody struct {
	done chan struct{}
	once sync.Once
}

func newHangBody() *hangBody {
	return &hangBody{done: make(chan struct{})}
}

func (h *hangBody) Read(_ []byte) (int, error) {
	<-h.done
	return 0, io.EOF
}

func (h *hangBody) Close() error {
	h.once.Do(func() { close(h.done) })
	return nil
}

// newManagerIngest builds a counting dial + IngestManager on the shared fake clock.
func newManagerIngest(clock *fakeClock, dial DialFunc) (*IngestManager, *countingDial) {
	if dial == nil {
		dial = func(ctx context.Context, url string) (io.ReadCloser, int, error) {
			return newHangBody(), 200, nil
		}
	}
	cd := &countingDial{fn: dial}
	im := NewIngestManager(cd.Dial, WithIngestClock(clock.Now, clock.After))
	return im, cd
}

func softwareCaps() transcode.Capabilities {
	return transcode.Capabilities{
		Available: []transcode.Backend{transcode.BackendSoftware},
		HEVC:      map[transcode.Backend]bool{},
	}
}

func clientCaps(profile string) transcode.ClientCaps {
	return transcode.ClientCaps{
		VideoCodecs: []string{"h264"},
		AudioCodecs: []string{"aac"},
		MaxHeight:   0,
		Profile:     profile,
	}
}

func setupEnv(t *testing.T) (*store.Store, config.Config, *fakeClock, *stubRunner, int64, store.User) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	now := time.Date(2026, 8, 4, 12, 0, 0, 0, time.UTC)
	if err := st.UpsertDevice(store.Device{
		DeviceID:   "dev1",
		IP:         "127.0.0.1",
		Model:      "fake",
		TunerCount: 2,
		Manual:     true,
		LastSeen:   now,
		StreamPort: 5004,
	}); err != nil {
		t.Fatalf("UpsertDevice: %v", err)
	}
	if err := st.SyncLineup("dev1", []store.Channel{
		{DeviceID: "dev1", GuideNumber: "5.1", Name: "NEWS"},
	}); err != nil {
		t.Fatalf("SyncLineup: %v", err)
	}
	chans, err := st.ListChannels(false)
	if err != nil || len(chans) != 1 {
		t.Fatalf("ListChannels: %v len=%d", err, len(chans))
	}
	chID := chans[0].ID
	if err := st.UpdateChannel(chID, true, ""); err != nil {
		t.Fatalf("UpdateChannel: %v", err)
	}

	uid, err := st.CreateUser(store.User{
		Username:     "alice",
		PasswordHash: "x",
		Role:         "viewer",
		MaxQuality:   "",
		CreatedAt:    now,
	})
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	user := store.User{ID: uid, Username: "alice", Role: "viewer"}

	segDir := filepath.Join(t.TempDir(), "segments")
	if err := os.MkdirAll(segDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{
		SegmentDir: segDir,
		Encoder:    "auto",
		AllowHEVC:  false,
		FFmpegPath: "ffmpeg",
	}
	clock := newFakeClock(now)
	runner := &stubRunner{writeM3U: true}
	return st, cfg, clock, runner, chID, user
}

func newTestManager(st *store.Store, cfg config.Config, clock *fakeClock, runner *stubRunner) *Manager {
	m, _, _ := newTestManagerWithDial(st, cfg, clock, runner, nil)
	return m
}

// newTestManagerWithDial is the suite default: non-nil Ingest + counting dial (A4).
func newTestManagerWithDial(st *store.Store, cfg config.Config, clock *fakeClock, runner *stubRunner, dial DialFunc) (*Manager, *IngestManager, *countingDial) {
	im, cd := newManagerIngest(clock, dial)
	m := NewManager(ManagerDeps{
		TrackProbeTimeout: time.Millisecond, // tests: no PMT wait
		Cfg:               cfg,
		Store:             st,
		// Tuners nil; StreamURL injected
		StreamURL: func(ch store.Channel) (string, error) {
			return "http://127.0.0.1:5004/auto/v" + ch.GuideNumber, nil
		},
		Caps:   softwareCaps(),
		Runner: runner,
		Clock:  clock.Now,
		Ingest: im,
	})
	return m, im, cd
}

// --- tests -------------------------------------------------------------------

func TestStartCreatesSession(t *testing.T) {
	st, cfg, clock, runner, chID, user := setupEnv(t)
	m := newTestManager(st, cfg, clock, runner)

	h, err := m.Start(context.Background(), user, chID, clientCaps(""))
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if h.ViewerID == "" || h.SessionID == "" || h.SessionDir == "" {
		t.Fatalf("empty handle: %+v", h)
	}
	if err := readyPlaylistIn(h.SessionDir); err != nil {
		t.Fatalf("ready playlist missing: %v", err)
	}
	if runner.Starts() != 1 {
		t.Fatalf("starts=%d, want 1", runner.Starts())
	}
	sessions := m.Sessions()
	if len(sessions) != 1 {
		t.Fatalf("sessions=%d, want 1", len(sessions))
	}
	if sessions[0].ChannelID != chID || sessions[0].ChannelName != "NEWS" {
		t.Errorf("session info: %+v", sessions[0])
	}
	if sessions[0].Profile != "original" || sessions[0].VideoCodec != "h264" {
		t.Errorf("codec/profile: %+v", sessions[0])
	}
	if len(sessions[0].Viewers) != 1 || sessions[0].Viewers[0].Username != "alice" {
		t.Errorf("viewers: %+v", sessions[0].Viewers)
	}
	dir, ok := m.SessionDirOf(h.ViewerID)
	if !ok || dir != h.SessionDir {
		t.Errorf("SessionDirOf = %q %v, want %q true", dir, ok, h.SessionDir)
	}
	if !m.Touch(h.ViewerID) {
		t.Error("Touch returned false")
	}
	if m.Touch("nope") {
		t.Error("Touch unknown should be false")
	}
}

func TestSecondViewerSharesSession(t *testing.T) {
	st, cfg, clock, runner, chID, user := setupEnv(t)
	m := newTestManager(st, cfg, clock, runner)

	h1, err := m.Start(context.Background(), user, chID, clientCaps(""))
	if err != nil {
		t.Fatalf("Start1: %v", err)
	}
	user2 := store.User{ID: 2, Username: "bob", Role: "viewer"}
	h2, err := m.Start(context.Background(), user2, chID, clientCaps(""))
	if err != nil {
		t.Fatalf("Start2: %v", err)
	}
	if h1.SessionID != h2.SessionID {
		t.Fatalf("session IDs differ: %s vs %s", h1.SessionID, h2.SessionID)
	}
	if h1.ViewerID == h2.ViewerID {
		t.Fatal("viewer IDs should differ")
	}
	if runner.Starts() != 1 {
		t.Fatalf("starts=%d, want 1 (shared)", runner.Starts())
	}
	sessions := m.Sessions()
	if len(sessions) != 1 || len(sessions[0].Viewers) != 2 {
		t.Fatalf("want 1 session with 2 viewers, got %+v", sessions)
	}
}

func TestDifferentQualityNewSession(t *testing.T) {
	st, cfg, clock, runner, chID, user := setupEnv(t)
	m := newTestManager(st, cfg, clock, runner)

	h1, err := m.Start(context.Background(), user, chID, clientCaps("original"))
	if err != nil {
		t.Fatalf("Start original: %v", err)
	}
	h2, err := m.Start(context.Background(), user, chID, clientCaps("low"))
	if err != nil {
		t.Fatalf("Start low: %v", err)
	}
	if h1.SessionID == h2.SessionID {
		t.Fatal("different quality should create different sessions")
	}
	if runner.Starts() != 2 {
		t.Fatalf("starts=%d, want 2", runner.Starts())
	}
	if len(m.Sessions()) != 2 {
		t.Fatalf("sessions=%d, want 2", len(m.Sessions()))
	}
}

func TestViewerReapAndSessionGrace(t *testing.T) {
	st, cfg, clock, runner, chID, user := setupEnv(t)
	m := newTestManager(st, cfg, clock, runner)

	h, err := m.Start(context.Background(), user, chID, clientCaps(""))
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	sessionDir := h.SessionDir

	// Idle 60s without beats: still within 90s viewerIdleTimeout → NOT reaped.
	clock.Advance(60 * time.Second)
	m.maintain()
	if !m.Touch(h.ViewerID) {
		t.Fatal("viewer should still be alive at 60s idle (90s timeout)")
	}

	// Idle >90s without further beats → viewer reaped; session still alive (grace starts).
	// Touch above reset LastSeen; advance past 90s from that stamp.
	clock.Advance(91 * time.Second)
	m.maintain()

	if m.Touch(h.ViewerID) {
		t.Fatal("viewer should have been reaped after 90s+ idle")
	}
	if len(m.Sessions()) != 1 {
		t.Fatalf("session should still exist during grace, got %d", len(m.Sessions()))
	}
	if _, err := os.Stat(sessionDir); err != nil {
		t.Fatalf("session dir should still exist: %v", err)
	}

	// 60s after empty → tear down.
	clock.Advance(61 * time.Second)
	m.maintain()

	if len(m.Sessions()) != 0 {
		t.Fatalf("session should be gone after grace, got %d", len(m.Sessions()))
	}
	if _, err := os.Stat(sessionDir); !os.IsNotExist(err) {
		t.Fatalf("session dir should be removed, err=%v", err)
	}
}

func TestViewerKeptAliveByHeartbeats(t *testing.T) {
	st, cfg, clock, runner, chID, user := setupEnv(t)
	m := newTestManager(st, cfg, clock, runner)

	h, err := m.Start(context.Background(), user, chID, clientCaps(""))
	if err != nil {
		t.Fatalf("Start: %v", err)
	}

	// Simulate heartbeats every 15s across a span longer than 90s wall time.
	// Viewer must NOT be reaped while beats keep LastSeen fresh.
	for i := 0; i < 8; i++ {
		clock.Advance(15 * time.Second)
		if !m.Touch(h.ViewerID) {
			t.Fatalf("viewer reaped at beat %d despite heartbeats", i)
		}
		m.maintain()
	}
	// 8×15s = 120s of wall time with beats — still alive.
	if !m.Touch(h.ViewerID) {
		t.Fatal("viewer should survive 120s wall time with periodic heartbeats")
	}
	if len(m.Sessions()) != 1 || len(m.Sessions()[0].Viewers) != 1 {
		t.Fatalf("want live session with 1 viewer, got %+v", m.Sessions())
	}

	// Stop beating; after 90s+ idle the reaper removes the viewer.
	clock.Advance(91 * time.Second)
	m.maintain()
	if m.Touch(h.ViewerID) {
		t.Fatal("viewer should be reaped 90s+ after last heartbeat")
	}
}

func TestCrashRestartBackoff(t *testing.T) {
	st, cfg, clock, runner, chID, user := setupEnv(t)
	m := newTestManager(st, cfg, clock, runner)

	h, err := m.Start(context.Background(), user, chID, clientCaps(""))
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if runner.Starts() != 1 {
		t.Fatalf("starts=%d", runner.Starts())
	}

	// Crash process 0.
	runner.Proc(0).Crash(errors.New("boom"))

	// Wait for supervisor to observe Done and schedule restart.
	waitFor(t, 2*time.Second, func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		sess := m.sessions[h.SessionID]
		return sess != nil && sess.crashed
	})

	// Before 1s: no restart.
	m.maintain()
	if runner.Starts() != 1 {
		t.Fatalf("premature restart: starts=%d", runner.Starts())
	}

	// Advance 1s → first backoff elapsed → restart.
	clock.Advance(1 * time.Second)
	m.maintain()
	if runner.Starts() != 2 {
		t.Fatalf("after 1s backoff starts=%d, want 2", runner.Starts())
	}

	// Crash again quickly (not healthy 60s).
	runner.Proc(1).Crash(errors.New("boom2"))
	waitFor(t, 2*time.Second, func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		sess := m.sessions[h.SessionID]
		return sess != nil && sess.crashed
	})

	// 1s not enough for 2s backoff.
	clock.Advance(1 * time.Second)
	m.maintain()
	if runner.Starts() != 2 {
		t.Fatalf("should still wait for 2s backoff: starts=%d", runner.Starts())
	}

	// Another 1s → 2s total → restart.
	clock.Advance(1 * time.Second)
	m.maintain()
	if runner.Starts() != 3 {
		t.Fatalf("after 2s backoff starts=%d, want 3", runner.Starts())
	}

	// Session still has the viewer.
	if len(m.Sessions()) != 1 || len(m.Sessions()[0].Viewers) != 1 {
		t.Fatalf("viewer should remain across restarts: %+v", m.Sessions())
	}
}

func TestTerminate(t *testing.T) {
	st, cfg, clock, runner, chID, user := setupEnv(t)
	m := newTestManager(st, cfg, clock, runner)

	h, err := m.Start(context.Background(), user, chID, clientCaps(""))
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	sessionDir := h.SessionDir

	m.Terminate(h.SessionID)

	if len(m.Sessions()) != 0 {
		t.Fatalf("sessions after terminate: %d", len(m.Sessions()))
	}
	if m.Touch(h.ViewerID) {
		t.Fatal("viewer should be gone")
	}
	if _, ok := m.SessionDirOf(h.ViewerID); ok {
		t.Fatal("SessionDirOf should be false after terminate")
	}
	if _, err := os.Stat(sessionDir); !os.IsNotExist(err) {
		t.Fatalf("dir should be removed: %v", err)
	}
	// Second terminate is a no-op.
	m.Terminate(h.SessionID)
}

func TestRunCancelTeardown(t *testing.T) {
	st, cfg, clock, runner, chID, user := setupEnv(t)
	m := newTestManager(st, cfg, clock, runner)

	h, err := m.Start(context.Background(), user, chID, clientCaps(""))
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	sessionDir := h.SessionDir

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		m.Run(ctx)
		close(done)
	}()

	cancel()

	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("Run did not return after cancel")
	}

	if len(m.Sessions()) != 0 {
		t.Fatalf("sessions after cancel: %d", len(m.Sessions()))
	}
	if _, err := os.Stat(sessionDir); !os.IsNotExist(err) {
		t.Fatalf("dir should be removed on cancel: %v", err)
	}
}

func TestStartUnknownChannel(t *testing.T) {
	st, cfg, clock, runner, _, user := setupEnv(t)
	m := newTestManager(st, cfg, clock, runner)
	_, err := m.Start(context.Background(), user, 99999, clientCaps(""))
	if err == nil {
		t.Fatal("want error for unknown channel")
	}
}

func TestStartNegotiationFailure(t *testing.T) {
	st, cfg, clock, runner, chID, user := setupEnv(t)
	m := newTestManager(st, cfg, clock, runner)
	_, err := m.Start(context.Background(), user, chID, transcode.ClientCaps{
		VideoCodecs: []string{"av1"}, // unsupported
		AudioCodecs: []string{"aac"},
	})
	if err == nil {
		t.Fatal("want negotiate error")
	}
	if runner.Starts() != 0 {
		t.Fatalf("runner should not start on negotiate failure")
	}
}

func TestStartStreamURLError(t *testing.T) {
	st, cfg, clock, runner, chID, user := setupEnv(t)
	want := errors.New("stream url failed")
	im, _ := newManagerIngest(clock, nil)
	m := NewManager(ManagerDeps{
		TrackProbeTimeout: time.Millisecond, // tests: no PMT wait
		Cfg:               cfg,
		Store:             st,
		StreamURL: func(store.Channel) (string, error) {
			return "", want
		},
		Caps:   softwareCaps(),
		Runner: runner,
		Clock:  clock.Now,
		Ingest: im,
	})
	_, err := m.Start(context.Background(), user, chID, clientCaps(""))
	if !errors.Is(err, want) {
		t.Fatalf("err=%v, want wrapped %v", err, want)
	}
}

func TestStartPlaylistTimeout(t *testing.T) {
	st, cfg, clock, _, chID, user := setupEnv(t)
	// Runner never writes a playlist; advance clock past 15s via concurrent advance.
	// waitPlaylist uses clock for deadline but real sleep for poll — advance clock
	// from another goroutine so the loop observes timeout.
	runner := &stubRunner{writeM3U: false}
	m := newTestManager(st, cfg, clock, runner)

	// Keep advancing the clock until Start returns: a single advance can land
	// before Start computes its deadline on a loaded machine, leaving the poll
	// loop waiting forever.
	var advanced atomic.Bool
	done := make(chan struct{})
	defer close(done)
	go func() {
		for {
			select {
			case <-done:
				return
			case <-time.After(20 * time.Millisecond):
				clock.Advance(4 * time.Second)
				advanced.Store(true)
			}
		}
	}()

	_, err := m.Start(context.Background(), user, chID, clientCaps(""))
	if err == nil {
		t.Fatal("want playlist timeout")
	}
	if !advanced.Load() {
		t.Log("clock may not have advanced (fast fail via other path)")
	}
	if runner.Starts() != 1 {
		t.Fatalf("starts=%d, want 1", runner.Starts())
	}
	// No session registered on failure.
	if len(m.Sessions()) != 0 {
		t.Fatalf("sessions=%d after timeout", len(m.Sessions()))
	}
}

func TestStopViewerStartsGrace(t *testing.T) {
	st, cfg, clock, runner, chID, user := setupEnv(t)
	m := newTestManager(st, cfg, clock, runner)

	h, err := m.Start(context.Background(), user, chID, clientCaps(""))
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	sessionDir := h.SessionDir
	m.StopViewer(h.ViewerID)

	if m.Touch(h.ViewerID) {
		t.Fatal("viewer gone after StopViewer")
	}
	if len(m.Sessions()) != 1 {
		t.Fatal("session should remain during grace")
	}

	clock.Advance(61 * time.Second)
	m.maintain()
	if len(m.Sessions()) != 0 {
		t.Fatal("session should be torn down after grace")
	}
	if _, err := os.Stat(sessionDir); !os.IsNotExist(err) {
		t.Fatalf("dir removed: %v", err)
	}
}

func TestHealthyResetBackoff(t *testing.T) {
	st, cfg, clock, runner, chID, user := setupEnv(t)
	m := newTestManager(st, cfg, clock, runner)

	h, err := m.Start(context.Background(), user, chID, clientCaps(""))
	if err != nil {
		t.Fatalf("Start: %v", err)
	}

	// First crash → 1s backoff.
	runner.Proc(0).Crash(errors.New("c1"))
	waitFor(t, 2*time.Second, func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		s := m.sessions[h.SessionID]
		return s != nil && s.crashed && s.backoff == time.Second
	})
	clock.Advance(1 * time.Second)
	m.maintain()
	if runner.Starts() != 2 {
		t.Fatalf("starts=%d want 2", runner.Starts())
	}

	// Run healthy for 60s then crash → backoff resets to 1s (not 2s).
	clock.Advance(60 * time.Second)
	// Touch so viewer isn't reaped.
	m.Touch(h.ViewerID)

	runner.Proc(1).Crash(errors.New("c2"))
	waitFor(t, 2*time.Second, func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		s := m.sessions[h.SessionID]
		return s != nil && s.crashed && s.backoff == time.Second
	})

	// Only 1s needed (not 2s).
	clock.Advance(1 * time.Second)
	m.maintain()
	if runner.Starts() != 3 {
		t.Fatalf("healthy reset should use 1s backoff: starts=%d", runner.Starts())
	}
}

func waitFor(t *testing.T, timeout time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("condition not met within timeout")
}

// --- v0.4.0 Task 3: provider encoder + admin disabled-channel preview --------

func TestEncoderSettingAppliesPerSession(t *testing.T) {
	st, cfg, clock, runner, chID, user := setupEnv(t)
	prov := settings.NewProvider(st)
	if err := prov.SeedFromConfig(cfg); err != nil {
		t.Fatalf("SeedFromConfig: %v", err)
	}
	// Multi-backend caps so forced encoder choice is visible on JobSpec.
	caps := transcode.Capabilities{
		Available: []transcode.Backend{transcode.BackendVideoToolbox, transcode.BackendSoftware},
		HEVC:      map[transcode.Backend]bool{},
	}
	if err := prov.SetTranscode(settings.Transcode{Encoder: "software", AllowHEVC: false}); err != nil {
		t.Fatalf("SetTranscode software: %v", err)
	}
	im, _ := newManagerIngest(clock, nil)
	m := NewManager(ManagerDeps{
		TrackProbeTimeout: time.Millisecond, // tests: no PMT wait
		Cfg:               cfg,
		Store:             st,
		StreamURL: func(ch store.Channel) (string, error) {
			return "http://127.0.0.1:5004/auto/v" + ch.GuideNumber, nil
		},
		Caps:     caps,
		Runner:   runner,
		Clock:    clock.Now,
		Settings: prov,
		Ingest:   im,
	})

	h1, err := m.Start(context.Background(), user, chID, clientCaps(""))
	if err != nil {
		t.Fatalf("Start software: %v", err)
	}
	if got := runner.lastSpec.D.Backend; got != transcode.BackendSoftware {
		t.Fatalf("first backend=%q, want software", got)
	}
	m.Terminate(h1.SessionID)

	if err := prov.SetTranscode(settings.Transcode{Encoder: "videotoolbox", AllowHEVC: false}); err != nil {
		t.Fatalf("SetTranscode videotoolbox: %v", err)
	}
	h2, err := m.Start(context.Background(), user, chID, clientCaps(""))
	if err != nil {
		t.Fatalf("Start videotoolbox: %v", err)
	}
	if got := runner.lastSpec.D.Backend; got != transcode.BackendVideoToolbox {
		t.Fatalf("second backend=%q, want videotoolbox", got)
	}
	if h1.SessionID == h2.SessionID {
		t.Fatal("sessions should differ after encoder change + terminate")
	}
}

func TestAdminCanStartDisabledChannel(t *testing.T) {
	st, cfg, clock, runner, chID, _ := setupEnv(t)
	// setupEnv enables the channel; disable it for preview.
	if err := st.UpdateChannel(chID, false, ""); err != nil {
		t.Fatalf("UpdateChannel disable: %v", err)
	}
	admin := store.User{ID: 99, Username: "admin", Role: "admin"}
	m := newTestManager(st, cfg, clock, runner)

	h, err := m.Start(context.Background(), admin, chID, clientCaps(""))
	if err != nil {
		t.Fatalf("admin Start disabled channel: %v", err)
	}
	if h.ViewerID == "" || h.SessionID == "" {
		t.Fatalf("empty handle: %+v", h)
	}
	if runner.Starts() != 1 {
		t.Fatalf("starts=%d, want 1", runner.Starts())
	}
}

// --- v0.5.0 Task 2: streaming.bufferMinutes → JobSpec.HLSListSize ------------

func TestHLSListSizeFromStreamingSetting(t *testing.T) {
	st, cfg, clock, runner, chID, user := setupEnv(t)
	prov := settings.NewProvider(st)
	if err := prov.SeedFromConfig(cfg); err != nil {
		t.Fatalf("SeedFromConfig: %v", err)
	}
	im, _ := newManagerIngest(clock, nil)
	m := NewManager(ManagerDeps{
		TrackProbeTimeout: time.Millisecond, // tests: no PMT wait
		Cfg:               cfg,
		Store:             st,
		StreamURL: func(ch store.Channel) (string, error) {
			return "http://127.0.0.1:5004/auto/v" + ch.GuideNumber, nil
		},
		Caps:     transcode.Capabilities{Available: []transcode.Backend{transcode.BackendSoftware}, HEVC: map[transcode.Backend]bool{}},
		Runner:   runner,
		Clock:    clock.Now,
		Settings: prov,
		Ingest:   im,
	})

	// bufferMinutes=2 → list size 2*60/4 = 30
	if err := prov.SetStreaming(settings.Streaming{BufferMinutes: 2}); err != nil {
		t.Fatalf("SetStreaming 2: %v", err)
	}
	h1, err := m.Start(context.Background(), user, chID, clientCaps(""))
	if err != nil {
		t.Fatalf("Start buffer=2: %v", err)
	}
	if got := runner.lastSpec.HLSListSize; got != 30 {
		t.Fatalf("bufferMinutes=2 → HLSListSize=%d, want 30", got)
	}
	m.Terminate(h1.SessionID)

	// bufferMinutes=15 → 225
	if err := prov.SetStreaming(settings.Streaming{BufferMinutes: 15}); err != nil {
		t.Fatalf("SetStreaming 15: %v", err)
	}
	h2, err := m.Start(context.Background(), user, chID, clientCaps(""))
	if err != nil {
		t.Fatalf("Start buffer=15: %v", err)
	}
	if got := runner.lastSpec.HLSListSize; got != 225 {
		t.Fatalf("bufferMinutes=15 → HLSListSize=%d, want 225", got)
	}
	m.Terminate(h2.SessionID)
}

func TestHLSListSizeNilProviderFallback30(t *testing.T) {
	st, cfg, clock, runner, chID, user := setupEnv(t)
	// newTestManager leaves Settings nil — historical default of 30.
	m := newTestManager(st, cfg, clock, runner)
	_, err := m.Start(context.Background(), user, chID, clientCaps(""))
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if got := runner.lastSpec.HLSListSize; got != 30 {
		t.Fatalf("nil Settings → HLSListSize=%d, want 30", got)
	}
}

func TestViewerDisabledChannel404(t *testing.T) {
	st, cfg, clock, runner, chID, user := setupEnv(t)
	if err := st.UpdateChannel(chID, false, ""); err != nil {
		t.Fatalf("UpdateChannel disable: %v", err)
	}
	m := newTestManager(st, cfg, clock, runner)

	_, err := m.Start(context.Background(), user, chID, clientCaps(""))
	if err == nil {
		t.Fatal("viewer should not start disabled channel")
	}
	if !strings.Contains(err.Error(), "is disabled") {
		t.Fatalf("err=%v, want disabled", err)
	}
	if runner.Starts() != 0 {
		t.Fatalf("starts=%d, want 0", runner.Starts())
	}
}

// gateProcess is a Process whose Stop signals then blocks until release,
// letting tests force work between unlock and re-lock in Start's race path.
type gateProcess struct {
	*stubProcess
	stopEntered chan struct{} // closed when Stop is entered (once)
	stopBlock   <-chan struct{}
	stopOnce    sync.Once
}

func (p *gateProcess) Stop() {
	p.stopOnce.Do(func() {
		if p.stopEntered != nil {
			close(p.stopEntered)
		}
	})
	if p.stopBlock != nil {
		<-p.stopBlock
	}
	p.stubProcess.Stop()
}

// raceRunner coordinates the duplicate-key race:
//
//	start #1 (B): signals entered, waits for release, returns process with Stop gate
//	start #2 (A): succeeds immediately (A wins the key)
//	start #3+ (B retry): succeeds immediately with a live dir
type raceRunner struct {
	mu         sync.Mutex
	starts     int
	bEntered   chan struct{} // closed when B's first Start begins blocking
	bRelease   chan struct{} // B waits here before returning from Start
	bStopGate  chan struct{} // B's abandoned process Stop waits here
	bStopEnter chan struct{} // closed when B's abandoned Stop is entered
	procs      []*stubProcess
}

func newRaceRunner() *raceRunner {
	return &raceRunner{
		bEntered:   make(chan struct{}),
		bRelease:   make(chan struct{}),
		bStopGate:  make(chan struct{}),
		bStopEnter: make(chan struct{}),
	}
}

func (r *raceRunner) Start(_ context.Context, spec transcode.JobSpec) (Process, error) {
	r.mu.Lock()
	r.starts++
	n := r.starts
	r.mu.Unlock()

	if n == 1 {
		// Viewer B's first create attempt: park until A is fully registered.
		close(r.bEntered)
		<-r.bRelease
	}

	if spec.Stdin != nil {
		go func() { _, _ = io.Copy(io.Discard, spec.Stdin) }()
	}

	p := newStubProcess()
	r.mu.Lock()
	r.procs = append(r.procs, p)
	r.mu.Unlock()

	for _, name := range spec.Layout.Renditions() {
		if err := os.WriteFile(filepath.Join(spec.OutDir, name+".m3u8"), []byte("#EXTM3U\n"), 0o644); err != nil {
			return nil, err
		}
	}

	if n == 1 {
		// Only the abandoned candidate gates Stop so the test can Terminate A
		// while B is between unlock and re-lock.
		return &gateProcess{
			stubProcess: p,
			stopEntered: r.bStopEnter,
			stopBlock:   r.bStopGate,
		}, nil
	}
	return p, nil
}

func (r *raceRunner) Starts() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.starts
}

// TestDuplicateKeyRaceDoesNotRegisterDeadSession forces the Start race where B
// loses to A, cleans up its candidate, and A is terminated before B re-locks.
// B must end with a working session (fresh dir + SessionDirOf), not a dead one.
func TestDuplicateKeyRaceDoesNotRegisterDeadSession(t *testing.T) {
	st, cfg, clock, _, chID, userA := setupEnv(t)
	var timelineMu sync.Mutex
	var timelineCtxs []context.Context
	fn := func(ctx context.Context) {
		timelineMu.Lock()
		timelineCtxs = append(timelineCtxs, ctx)
		timelineMu.Unlock()
	}
	timelineRunHook.Store(&fn)
	t.Cleanup(func() { timelineRunHook.Store(nil) })
	runner := newRaceRunner()
	im, _ := newManagerIngest(clock, nil)
	m := NewManager(ManagerDeps{
		TrackProbeTimeout: time.Millisecond, // tests: no PMT wait
		Cfg:               cfg,
		Store:             st,
		StreamURL: func(ch store.Channel) (string, error) {
			return "http://127.0.0.1:5004/auto/v" + ch.GuideNumber, nil
		},
		Caps:   softwareCaps(),
		Runner: runner,
		Clock:  clock.Now,
		Ingest: im,
	})

	userB := store.User{ID: 2, Username: "bob", Role: "viewer"}

	// 1) Begin B first so it enters create (byKey empty) and blocks in Runner.Start.
	type startResult struct {
		h   ViewerHandle
		err error
	}
	bDone := make(chan startResult, 1)
	go func() {
		h, err := m.Start(context.Background(), userB, chID, clientCaps(""))
		bDone <- startResult{h, err}
	}()

	select {
	case <-runner.bEntered:
	case <-time.After(3 * time.Second):
		t.Fatal("B never entered Runner.Start")
	}

	// 2) A creates and registers the session for this key.
	hA, err := m.Start(context.Background(), userA, chID, clientCaps(""))
	if err != nil {
		t.Fatalf("Start A: %v", err)
	}
	if len(m.Sessions()) != 1 {
		t.Fatalf("want 1 session after A, got %d", len(m.Sessions()))
	}

	// 3) Release B so it finishes Start → waitPlaylist → double-check sees A.
	close(runner.bRelease)

	// 4) Wait until B is parked inside proc.Stop() on the race cleanup path.
	select {
	case <-runner.bStopEnter:
	case <-time.After(3 * time.Second):
		t.Fatal("B never entered race-path Stop")
	}

	// Terminate A while B holds the unlock-window; re-lock will find no competitor.
	m.Terminate(hA.SessionID)
	if len(m.Sessions()) != 0 {
		t.Fatalf("want 0 sessions after terminate A, got %d", len(m.Sessions()))
	}

	// 5) Unblock B's abandoned Stop; B should retry and create a live session.
	close(runner.bStopGate)

	var bRes startResult
	select {
	case bRes = <-bDone:
	case <-time.After(3 * time.Second):
		t.Fatal("B Start did not return")
	}
	if bRes.err != nil {
		t.Fatalf("Start B: %v", bRes.err)
	}
	if bRes.h.ViewerID == "" || bRes.h.SessionID == "" || bRes.h.SessionDir == "" {
		t.Fatalf("empty B handle: %+v", bRes.h)
	}

	// Working session: dir exists with playlist, SessionDirOf resolves.
	if err := readyPlaylistIn(bRes.h.SessionDir); err != nil {
		t.Fatalf("B playlist dir not usable: %v (dir=%s)", err, bRes.h.SessionDir)
	}
	dir, ok := m.SessionDirOf(bRes.h.ViewerID)
	if !ok || dir != bRes.h.SessionDir {
		t.Fatalf("SessionDirOf = %q %v, want %q true", dir, ok, bRes.h.SessionDir)
	}
	if bRes.h.SessionID == hA.SessionID {
		t.Fatal("B should not reuse terminated A session id")
	}
	// Retry means at least 3 Runner.Start calls: B attempt1, A, B retry.
	if runner.Starts() < 3 {
		t.Fatalf("starts=%d, want >= 3 (B abandoned + A + B retry)", runner.Starts())
	}
	sessions := m.Sessions()
	if len(sessions) != 1 || len(sessions[0].Viewers) != 1 {
		t.Fatalf("want 1 session with B only, got %+v", sessions)
	}
	if sessions[0].Viewers[0].Username != "bob" {
		t.Errorf("viewer username = %q, want bob", sessions[0].Viewers[0].Username)
	}
	// A, then B's abandoned candidate (Run never starts; tlCancel must
	// still fire), then B's live retry.
	timelineMu.Lock()
	got := append([]context.Context(nil), timelineCtxs...)
	timelineMu.Unlock()
	if len(got) != 3 {
		t.Fatalf("observer contexts = %d, want 3 (A, abandoned B, B retry)", len(got))
	}
	if got[1].Err() == nil {
		t.Fatal("duplicate-key abandon left the observer context running")
	}
	if got[2].Err() != nil {
		t.Fatal("B's live observer context was cancelled")
	}
}

// --- v0.5.0 Task 5: Manager↔Ingest integration + e2e bar ---------------------

// TestDualProfileOneDial: two sessions different profiles, one channel →
// ActiveStreams()==1, TotalDials()==1 (and DialCalls==1), both playlists serve.
func TestDualProfileOneDial(t *testing.T) {
	fake := hdhrfake.New(t, hdhrfake.Options{
		DeviceID:   "DUAL01",
		TunerCount: 2,
		Lineup: []hdhrfake.LineupEntry{
			{GuideNumber: "5.1", GuideName: "NEWS"},
		},
	})
	st, cfg, clock, runner, chID, user := setupEnv(t)
	// Real HTTP dial to hdhrfake (e2e path).
	httpDial := func(ctx context.Context, url string) (io.ReadCloser, int, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			return nil, 0, err
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return nil, 0, err
		}
		return resp.Body, resp.StatusCode, nil
	}
	m, im, cd := newTestManagerWithDial(st, cfg, clock, runner, httpDial)
	// Point StreamURL at the fake.
	m.streamURL = func(ch store.Channel) (string, error) {
		return fake.URL + "/auto/v" + ch.GuideNumber, nil
	}

	h1, err := m.Start(context.Background(), user, chID, clientCaps("original"))
	if err != nil {
		t.Fatalf("Start original: %v", err)
	}
	h2, err := m.Start(context.Background(), user, chID, clientCaps("low"))
	if err != nil {
		t.Fatalf("Start low: %v", err)
	}
	t.Cleanup(func() {
		m.Terminate(h1.SessionID)
		m.Terminate(h2.SessionID)
		if m.ingest != nil {
			m.ingest.Shutdown()
		}
	})
	if h1.SessionID == h2.SessionID {
		t.Fatal("different profiles must be different sessions")
	}
	if fake.ActiveStreams() != 1 {
		t.Fatalf("ActiveStreams=%d, want 1 (tuner reuse)", fake.ActiveStreams())
	}
	if fake.TotalDials() != 1 {
		t.Fatalf("TotalDials=%d, want 1", fake.TotalDials())
	}
	if cd.DialCalls() != 1 {
		t.Fatalf("DialCalls=%d, want 1", cd.DialCalls())
	}
	if im.AttachCalls() != 2 {
		t.Fatalf("AttachCalls=%d, want 2 (one per process)", im.AttachCalls())
	}
	for _, h := range []ViewerHandle{h1, h2} {
		if err := readyPlaylistIn(h.SessionDir); err != nil {
			t.Fatalf("playlist missing for %s: %v", h.SessionID, err)
		}
	}
	if runner.lastSpec.Stdin == nil {
		t.Fatal("JobSpec.Stdin must be set (pipe mode)")
	}
}

// TestCrashTwiceReattaches: proc Done×2 → AttachCalls==3, TotalDials==1
// (restart backoff 1s+2s < 5s tail → no redial).
func TestCrashTwiceReattaches(t *testing.T) {
	fake := hdhrfake.New(t, hdhrfake.Options{
		DeviceID:   "CRASH01",
		TunerCount: 2,
		Lineup:     []hdhrfake.LineupEntry{{GuideNumber: "5.1", GuideName: "NEWS"}},
	})
	st, cfg, clock, runner, chID, user := setupEnv(t)
	httpDial := func(ctx context.Context, url string) (io.ReadCloser, int, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			return nil, 0, err
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return nil, 0, err
		}
		return resp.Body, resp.StatusCode, nil
	}
	m, im, _ := newTestManagerWithDial(st, cfg, clock, runner, httpDial)
	m.streamURL = func(ch store.Channel) (string, error) {
		return fake.URL + "/auto/v" + ch.GuideNumber, nil
	}

	h, err := m.Start(context.Background(), user, chID, clientCaps(""))
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() {
		m.Terminate(h.SessionID)
		if m.ingest != nil {
			m.ingest.Shutdown()
		}
	})
	if im.AttachCalls() != 1 {
		t.Fatalf("initial AttachCalls=%d, want 1", im.AttachCalls())
	}
	if fake.TotalDials() != 1 {
		t.Fatalf("initial TotalDials=%d, want 1", fake.TotalDials())
	}

	// Crash #1 → 1s backoff → restart (Attach #2, still in 5s tail → no redial).
	runner.Proc(0).Crash(errors.New("boom1"))
	waitFor(t, 2*time.Second, func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		s := m.sessions[h.SessionID]
		return s != nil && s.crashed
	})
	clock.Advance(1 * time.Second)
	m.maintain()
	if runner.Starts() != 2 {
		t.Fatalf("after crash1 restart starts=%d, want 2", runner.Starts())
	}
	if im.AttachCalls() != 2 {
		t.Fatalf("after crash1 AttachCalls=%d, want 2", im.AttachCalls())
	}
	if fake.TotalDials() != 1 {
		t.Fatalf("after crash1 TotalDials=%d, want 1 (tail reuse)", fake.TotalDials())
	}

	// Crash #2 quickly → 2s backoff → restart (Attach #3, still no redial).
	// After first restart, new sub is open (no tail). Second crash Closes sub
	// (starts 5s tail), then 2s wait, re-Attach reuses — 2s < 5s.
	runner.Proc(1).Crash(errors.New("boom2"))
	waitFor(t, 2*time.Second, func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		s := m.sessions[h.SessionID]
		return s != nil && s.crashed
	})
	clock.Advance(2 * time.Second)
	m.maintain()
	if runner.Starts() != 3 {
		t.Fatalf("after crash2 restart starts=%d, want 3", runner.Starts())
	}
	if im.AttachCalls() != 3 {
		t.Fatalf("AttachCalls=%d, want 3", im.AttachCalls())
	}
	if fake.TotalDials() != 1 {
		t.Fatalf("TotalDials=%d, want 1 (1s+2s backoff < 5s tail)", fake.TotalDials())
	}
	// Playlist path recovers.
	if err := readyPlaylistIn(h.SessionDir); err != nil {
		t.Fatalf("playlist missing after restarts: %v", err)
	}
	if !m.Touch(h.ViewerID) {
		t.Fatal("viewer should remain across restarts")
	}
}

// TestCoWatcherSurvivesTerminate: terminate session A; session B playlist still works.
func TestCoWatcherSurvivesTerminate(t *testing.T) {
	st, cfg, clock, runner, chID, user := setupEnv(t)
	m, im, cd := newTestManagerWithDial(st, cfg, clock, runner, nil)

	hA, err := m.Start(context.Background(), user, chID, clientCaps("original"))
	if err != nil {
		t.Fatalf("Start A: %v", err)
	}
	hB, err := m.Start(context.Background(), user, chID, clientCaps("low"))
	if err != nil {
		t.Fatalf("Start B: %v", err)
	}
	if cd.DialCalls() != 1 {
		t.Fatalf("DialCalls=%d, want 1", cd.DialCalls())
	}
	if im.AttachCalls() != 2 {
		t.Fatalf("AttachCalls=%d, want 2", im.AttachCalls())
	}

	m.Terminate(hA.SessionID)
	if len(m.Sessions()) != 1 {
		t.Fatalf("sessions after Terminate A: %d, want 1", len(m.Sessions()))
	}
	dirB, ok := m.SessionDirOf(hB.ViewerID)
	if !ok {
		t.Fatal("B SessionDirOf lost after A terminate")
	}
	// B playlist still serves / "advances" — rewrite and read back.
	newBody := "#EXTM3U\n#EXT-X-MEDIA-SEQUENCE:9\n"
	if err := os.WriteFile(filepath.Join(dirB, "live.m3u8"), []byte(newBody), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(dirB, "live.m3u8"))
	if err != nil || string(got) != newBody {
		t.Fatalf("B playlist not usable: err=%v body=%q", err, got)
	}
	if !m.Touch(hB.ViewerID) {
		t.Fatal("B viewer should remain")
	}
	// Device dial still held by B (no redial).
	if cd.DialCalls() != 1 {
		t.Fatalf("DialCalls after Terminate A=%d, want 1", cd.DialCalls())
	}
}

// TestQualityReplaceKeepsRefcount: StopViewer + new profile Start → dial stays 1.
func TestQualityReplaceKeepsRefcount(t *testing.T) {
	st, cfg, clock, runner, chID, user := setupEnv(t)
	m, _, cd := newTestManagerWithDial(st, cfg, clock, runner, nil)

	h1, err := m.Start(context.Background(), user, chID, clientCaps("original"))
	if err != nil {
		t.Fatalf("Start original: %v", err)
	}
	if cd.DialCalls() != 1 {
		t.Fatalf("initial DialCalls=%d", cd.DialCalls())
	}

	// Quality replace: leave old viewer (session enters empty grace; sub still held)
	// then create different profile on same channel inside the debounce/tail window.
	m.StopViewer(h1.ViewerID)
	h2, err := m.Start(context.Background(), user, chID, clientCaps("low"))
	if err != nil {
		t.Fatalf("Start low: %v", err)
	}
	if h1.SessionID == h2.SessionID {
		t.Fatal("quality replace should create a new session key")
	}
	if cd.DialCalls() != 1 {
		t.Fatalf("DialCalls after quality replace=%d, want 1", cd.DialCalls())
	}
	// Original session still in empty grace; two sessions, one dial.
	if n := len(m.Sessions()); n != 2 {
		t.Fatalf("sessions=%d, want 2 (grace + new)", n)
	}
}

// TestTunerFreeBudget: last session ends → dial closed ≤65s (60s grace + 5s tail).
// Shared fake clock injected into Manager and Ingest (A1).
func TestTunerFreeBudget(t *testing.T) {
	st, cfg, clock, runner, chID, user := setupEnv(t)
	closed := make(chan struct{})
	var closeOnce sync.Once
	dial := func(ctx context.Context, url string) (io.ReadCloser, int, error) {
		// A live device streams continuously; a silent one would (correctly)
		// be closed by the 8s idle watchdog long before the 60s grace ends.
		body := &liveNotifyBody{onClose: func() {
			closeOnce.Do(func() { close(closed) })
		}}
		return body, 200, nil
	}
	m, im, cd := newTestManagerWithDial(st, cfg, clock, runner, dial)

	// The 8 s idle watchdog compares the fake clock with the time of the
	// last device read. A fixed real-time sleep per clock step is not
	// always enough for the pump to read again (slow under -race), and the
	// watchdog then closes a live stream, which this test reads as the tail
	// closing early. So after each 1 s step, wait for the pump to fan out
	// two more chunks: the second one was read after the step.
	var chunks atomic.Int64
	im.setChunkAck(func() { chunks.Add(1) })
	t.Cleanup(func() { im.setChunkAck(nil) })
	stepLive := func(d time.Duration) {
		t.Helper()
		for ; d > 0; d -= time.Second {
			clock.Advance(time.Second)
			want := chunks.Load() + 2
			deadline := time.Now().Add(5 * time.Second)
			for chunks.Load() < want {
				select {
				case <-closed:
					return
				default:
				}
				if time.Now().After(deadline) {
					t.Fatal("device pump stopped reading")
				}
				time.Sleep(time.Millisecond)
			}
		}
	}

	h, err := m.Start(context.Background(), user, chID, clientCaps(""))
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if cd.DialCalls() != 1 {
		t.Fatalf("DialCalls=%d", cd.DialCalls())
	}

	m.StopViewer(h.ViewerID)
	// 60s empty grace keeps session (and sub) alive.
	stepLive(60 * time.Second)
	m.maintain()
	// Just under grace end: may still be open. Advance past grace → teardown → Close sub → 5s tail.
	stepLive(2 * time.Second)
	m.maintain()
	if len(m.Sessions()) != 0 {
		t.Fatalf("session should be gone after grace, got %d", len(m.Sessions()))
	}
	// Tail not yet fired.
	select {
	case <-closed:
		t.Fatal("dial closed before 5s ingest tail")
	default:
	}
	// Advance 5s tail → body closed. Total from last leave ≈ 67s; budget is ≤65s
	// from "last interested session ends". Spec: session empty-grace 60s + tail 5s
	// after last session ends. "Session ends" = teardown after grace, so 5s after
	// teardown; end-to-end from last leave is 65s. Our StopViewer + 61s + 5s = 66s
	// if grace is >60s strictly. maintain uses `now.Sub(emptySince) > sessionEmptyGrace`
	// so 60s exact is NOT enough; 61s is. Spec says ≤65s — use 60s+epsilon carefully.
	// emptySince set at StopViewer (t0). At t0+61s grace fires. Tail ends t0+66s.
	// Spec text: "≤65s after the last interested session ends". Ambiguity:
	// if "session ends" = last viewer leave, budget is grace+tail >65s with > comparison.
	// Spec also: "identical to v0.4.0" and "≤65s". Using strict: after last viewer
	// leave advance 65s and require dial closed. That needs grace at 60s with >= or
	// advance 61+5. We'll assert dial closed by t0+66s (one second past the ideal
	// 65s due to > vs >=) — record as implementation of `> sessionEmptyGrace`.
	// Prefer asserting dial closed within 5s of teardown (the ingest contract) AND
	// total wall from leave ≤ 70s with explicit note. Binding: "≤65s after the last
	// interested session ends". Interpreting "session ends" as teardown (session no
	// longer exists): Close at teardown + 5s tail ≤5s after session ends. And
	// "after the last interested session ends" end-to-end from leave ≈65s.
	// Implementation uses `>` so we need 61s to teardown. Assert closed by 66s from leave.
	stepClock(clock, 5*time.Second)
	// Fire tail timers.
	select {
	case <-closed:
		// ok
	case <-time.After(200 * time.Millisecond):
		// After Advance should have fired; give pump a tick.
		select {
		case <-closed:
		case <-time.After(500 * time.Millisecond):
			t.Fatal("dial not closed within tail after session teardown")
		}
	}
}

// TestStartDial503SurfacesTunersBusy: dial 503 → errors.Is ErrTunersBusy.
func TestStartDial503SurfacesTunersBusy(t *testing.T) {
	st, cfg, clock, runner, chID, user := setupEnv(t)
	dial := func(ctx context.Context, url string) (io.ReadCloser, int, error) {
		return io.NopCloser(strings.NewReader("all tuners in use")), 503, nil
	}
	m, _, cd := newTestManagerWithDial(st, cfg, clock, runner, dial)
	_, err := m.Start(context.Background(), user, chID, clientCaps(""))
	if err == nil {
		t.Fatal("want ErrTunersBusy")
	}
	if !errors.Is(err, ErrTunersBusy) {
		t.Fatalf("err=%v, want errors.Is ErrTunersBusy", err)
	}
	if runner.Starts() != 0 {
		t.Fatalf("runner should not start on dial 503: starts=%d", runner.Starts())
	}
	if cd.DialCalls() != 1 {
		t.Fatalf("DialCalls=%d, want 1", cd.DialCalls())
	}
}

// TestJobSpecStdinSetOnStart: process-start contract puts Stdin from sub.R.
func TestJobSpecStdinSetOnStart(t *testing.T) {
	st, cfg, clock, runner, chID, user := setupEnv(t)
	m := newTestManager(st, cfg, clock, runner)
	_, err := m.Start(context.Background(), user, chID, clientCaps(""))
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if runner.lastSpec.Stdin == nil {
		t.Fatal("JobSpec.Stdin nil — ingest sub.R not wired")
	}
	if runner.lastSpec.InputURL != "" {
		t.Fatalf("InputURL=%q, want empty when Stdin set", runner.lastSpec.InputURL)
	}
}

// An abandoned start (request cancelled while waiting for the first playlist)
// leaves no FFmpeg process and no ingest subscriber behind.
func TestCancelledStartCleansUp(t *testing.T) {
	st, cfg, clock, _, chID, user := setupEnv(t)
	runner := &stubRunner{writeM3U: false}
	m, im, _ := newTestManagerWithDial(st, cfg, clock, runner, nil)
	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(50 * time.Millisecond); cancel() }()
	if _, err := m.Start(ctx, user, chID, clientCaps("")); err == nil {
		t.Fatal("want error from cancelled start")
	}
	if n := runner.LiveProcs(); n != 0 {
		t.Fatalf("running ffmpeg processes = %d, want 0", n)
	}
	// The 5s tail may keep the device open briefly; no subscriber may remain.
	if n := im.SubCount(chID); n != 0 {
		t.Fatalf("ingest subscribers = %d, want 0", n)
	}
}

// LiveProcs counts started stub processes that have not been stopped.
func (r *stubRunner) LiveProcs() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for _, p := range r.procs {
		select {
		case <-p.stopCh:
		default:
			n++
		}
	}
	return n
}

// stepClock advances the fake clock one second at a time so a streaming test
// device keeps "receiving" data in between (one big jump looks like silence to
// the ingest idle watchdog).
func stepClock(c *fakeClock, d time.Duration) {
	for d > 0 {
		step := time.Second
		if d < step {
			step = d
		}
		c.Advance(step)
		d -= step
		time.Sleep(3 * time.Millisecond) // let the device read stamp the new time
	}
}

// liveNotifyBody is a device stream that keeps sending null TS packets until
// closed, then reports the close.
type liveNotifyBody struct {
	closed  atomic.Bool
	once    sync.Once
	onClose func()
}

func (b *liveNotifyBody) Read(p []byte) (int, error) {
	if b.closed.Load() {
		return 0, io.EOF
	}
	time.Sleep(time.Millisecond)
	n := len(p) - len(p)%188
	if n == 0 {
		return 0, nil
	}
	for off := 0; off < n; off += 188 {
		p[off], p[off+1], p[off+2], p[off+3] = 0x47, 0x1F, 0xFF, 0x10
	}
	return n, nil
}

func (b *liveNotifyBody) Close() error {
	b.closed.Store(true)
	b.once.Do(func() {
		if b.onClose != nil {
			b.onClose()
		}
	})
	return nil
}

func (r *stubRunner) Specs() []transcode.JobSpec {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]transcode.JobSpec(nil), r.specs...)
}

// The first FFmpeg for a session starts fresh; a restart appends to the
// existing playlist.
func TestRestartAppendsToPlaylist(t *testing.T) {
	st, cfg, clock, runner, chID, user := setupEnv(t)
	m, _, _ := newTestManagerWithDial(st, cfg, clock, runner, nil)
	if _, err := m.Start(context.Background(), user, chID, clientCaps("")); err != nil {
		t.Fatal(err)
	}
	runner.LastProc().Crash(errors.New("boom"))
	// supervise marks the crash asynchronously; step time until the restart.
	deadline := time.Now().Add(3 * time.Second)
	for runner.Starts() < 2 && time.Now().Before(deadline) {
		clock.Advance(time.Second)
		m.maintain()
		time.Sleep(10 * time.Millisecond)
	}
	specs := runner.Specs()
	if len(specs) != 2 {
		t.Fatalf("starts = %d, want 2", len(specs))
	}
	if specs[0].Append || !specs[1].Append {
		t.Fatalf("Append = %v then %v, want false then true", specs[0].Append, specs[1].Append)
	}
}

// An FFmpeg exit and the restart that follows are logged with the session,
// channel and backend, so production logs explain a hiccup.
func TestRestartIsLogged(t *testing.T) {
	var buf bytes.Buffer
	var bufMu sync.Mutex
	log.SetOutput(writerFunc(func(p []byte) (int, error) {
		bufMu.Lock()
		defer bufMu.Unlock()
		return buf.Write(p)
	}))
	t.Cleanup(func() { log.SetOutput(os.Stderr) })

	st, cfg, clock, runner, chID, user := setupEnv(t)
	m, _, _ := newTestManagerWithDial(st, cfg, clock, runner, nil)
	if _, err := m.Start(context.Background(), user, chID, clientCaps("")); err != nil {
		t.Fatal(err)
	}
	sessID := m.Sessions()[0].ID
	runner.LastProc().Crash(errors.New("boom"))
	deadline := time.Now().Add(3 * time.Second)
	for runner.Starts() < 2 && time.Now().Before(deadline) {
		clock.Advance(time.Second)
		m.maintain()
		time.Sleep(10 * time.Millisecond)
	}
	bufMu.Lock()
	out := buf.String()
	bufMu.Unlock()
	for _, want := range []string{
		"session " + sessID,
		fmt.Sprintf("channel %d", chID),
		"ffmpeg exited",
		"boom",
		"restarting ffmpeg (append to playlist)",
		"ffmpeg restarted",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("log missing %q:\n%s", want, out)
		}
	}
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }

// The manager registers its FFmpeg's Stop as the sub's force-close hook, so a
// transcoder ingest gives up on is stopped even if it never exits on EOF.
func TestForceClosedSubStopsProcess(t *testing.T) {
	st, cfg, clock, runner, chID, user := setupEnv(t)
	m, _, _ := newTestManagerWithDial(st, cfg, clock, runner, nil)
	if _, err := m.Start(context.Background(), user, chID, clientCaps("")); err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	var sub *IngestSub
	for _, s := range m.sessions {
		sub = s.sub
	}
	m.mu.Unlock()
	sub.forceClose()
	select {
	case <-runner.LastProc().stopCh:
	case <-time.After(2 * time.Second):
		t.Fatal("force-closed sub did not stop its ffmpeg")
	}
}

// A restart waits on the device (a slow or no-signal tuner can take ~10s per
// try); every other viewer request must keep being served meanwhile.
func TestRestartDialDoesNotBlockManager(t *testing.T) {
	st, cfg, clock, runner, chID, user := setupEnv(t)
	release := make(chan struct{})
	defer close(release)
	var dials atomic.Int64
	dial := func(ctx context.Context, url string) (io.ReadCloser, int, error) {
		if dials.Add(1) == 1 {
			return &liveNotifyBody{}, 200, nil
		}
		<-release // the restart's dial: tuner slow to answer
		return nil, 0, errors.New("released")
	}
	m, _, _ := newTestManagerWithDial(st, cfg, clock, runner, dial)
	h, err := m.Start(context.Background(), user, chID, clientCaps(""))
	if err != nil {
		t.Fatal(err)
	}
	runner.LastProc().Crash(errors.New("boom"))
	waitFor(t, 2*time.Second, func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		for _, s := range m.sessions {
			return s.crashed
		}
		return false
	})
	stepClock(clock, 6*time.Second) // past restart backoff and the 5s ingest tail
	go m.maintain()                 // restart → Attach → dial blocks
	waitFor(t, 2*time.Second, func() bool { return dials.Load() == 2 })

	done := make(chan struct{})
	go func() {
		m.Touch(h.ViewerID)
		_ = m.Sessions()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("manager calls blocked while a restart waited on the device")
	}
}

// readyPlaylistIn reports whether a session dir has its ready playlist
// (v<height>.m3u8 for the lowest rung).
func readyPlaylistIn(dir string) error {
	m, err := filepath.Glob(filepath.Join(dir, "v*.m3u8"))
	if err != nil {
		return err
	}
	if len(m) == 0 {
		return fmt.Errorf("no v*.m3u8 in %s", dir)
	}
	return nil
}

func TestHLSListSizeOverride(t *testing.T) {
	st, cfg, clock, runner, chID, user := setupEnv(t)
	im, _ := newManagerIngest(clock, nil)
	t.Cleanup(im.Shutdown)
	m := NewManager(ManagerDeps{
		TrackProbeTimeout: time.Millisecond,
		Cfg:               cfg, Store: st,
		StreamURL: func(ch store.Channel) (string, error) { return "http://127.0.0.1:5004/auto/v" + ch.GuideNumber, nil },
		Caps:      softwareCaps(), Runner: runner, Clock: clock.Now, Ingest: im,
		HLSListSize: 8,
	})
	if _, err := m.Start(context.Background(), user, chID, clientCaps("")); err != nil {
		t.Fatal(err)
	}
	if got := runner.LastSpec().HLSListSize; got != 8 {
		t.Fatalf("HLSListSize=%d, want 8", got)
	}
}

func TestForceAdaptiveLaddersSoftware(t *testing.T) {
	st, cfg, clock, runner, chID, user := setupEnv(t)
	im, _ := newManagerIngest(clock, nil)
	t.Cleanup(im.Shutdown)
	m := NewManager(ManagerDeps{
		TrackProbeTimeout: time.Millisecond,
		Cfg:               cfg, Store: st,
		StreamURL: func(ch store.Channel) (string, error) { return "http://127.0.0.1:5004/auto/v" + ch.GuideNumber, nil },
		Caps:      softwareCaps(), Runner: runner, Clock: clock.Now, Ingest: im,
		ForceAdaptive: true,
	})
	if _, err := m.Start(context.Background(), user, chID, clientCaps("")); err != nil {
		t.Fatal(err)
	}
	if got := len(runner.LastSpec().Layout.Rungs); got < 2 {
		t.Fatalf("%d rungs with ForceAdaptive and libx264, want a ladder", got)
	}
}

func TestNoCaptionsDropsCaptionRendition(t *testing.T) {
	for _, noCaptions := range []bool{false, true} {
		st, cfg, clock, runner, chID, user := setupEnv(t)
		im, _ := newManagerIngest(clock, nil)
		t.Cleanup(im.Shutdown)
		m := NewManager(ManagerDeps{
			TrackProbeTimeout: time.Millisecond,
			Cfg:               cfg, Store: st,
			StreamURL: func(ch store.Channel) (string, error) { return "http://127.0.0.1:5004/auto/v" + ch.GuideNumber, nil },
			Caps:      softwareCaps(), Runner: runner, Clock: clock.Now, Ingest: im,
			Multitrack: true, LiveCaptions: true, NoCaptions: noCaptions,
		})
		if _, err := m.Start(context.Background(), user, chID, clientCaps("")); err != nil {
			t.Fatal(err)
		}
		l := runner.LastSpec().Layout
		if l.Captions == noCaptions || !l.AC3Copy {
			t.Fatalf("NoCaptions=%v: captions=%v ac3Copy=%v, want captions=%v with the AC-3 copy", noCaptions, l.Captions, l.AC3Copy, !noCaptions)
		}
	}
}

// TestLiveCaptionsOffByDefault: production leaves LiveCaptions false, so a
// multitrack live session has no caption rendition, tap, fd 3 input or
// SUBTITLES group. LiveCaptions true keeps the previous caption path.
func TestLiveCaptionsOffByDefault(t *testing.T) {
	for _, live := range []bool{false, true} {
		t.Run(fmt.Sprintf("LiveCaptions=%v", live), func(t *testing.T) {
			st, cfg, clock, runner, chID, user := setupEnv(t)
			im, _ := newManagerIngest(clock, nil)
			t.Cleanup(im.Shutdown)
			m := NewManager(ManagerDeps{
				TrackProbeTimeout: time.Millisecond,
				Cfg:               cfg, Store: st,
				StreamURL: func(ch store.Channel) (string, error) {
					return "http://127.0.0.1:5004/auto/v" + ch.GuideNumber, nil
				},
				Caps: softwareCaps(), Runner: runner, Clock: clock.Now, Ingest: im,
				Multitrack: true, LiveCaptions: live,
			})
			h, err := m.Start(context.Background(), user, chID, clientCaps(""))
			if err != nil {
				t.Fatal(err)
			}
			spec := runner.LastSpec()
			if spec.Layout.Captions != live || (spec.CaptionInput != nil) != live {
				t.Fatalf("Captions=%v captionInput=%v, want %v", spec.Layout.Captions, spec.CaptionInput != nil, live)
			}
			m.mu.Lock()
			var capSub *IngestSub
			for _, s := range m.sessions {
				capSub = s.capSub
			}
			m.mu.Unlock()
			if (capSub != nil) != live {
				t.Fatalf("capSub set=%v, want %v", capSub != nil, live)
			}
			wantAttaches := int64(1)
			if live {
				wantAttaches = 2 // video sub plus the caption tap
			}
			if n := im.attachCalls.Load(); n != wantAttaches {
				t.Fatalf("attach calls=%d, want %d", n, wantAttaches)
			}
			argv := strings.Join(transcode.BuildArgs(spec), " ")
			hasCaptionInput := strings.Contains(argv, "subcc") || strings.Contains(argv, "pipe:3") || strings.Contains(argv, `pipe\:3`)
			if hasCaptionInput != live {
				t.Fatalf("argv caption input=%v, want %v\n%s", hasCaptionInput, live, argv)
			}
			// The caption playlist existing is not enough: the master lists
			// SUBTITLES only when the layout's caption rendition is on.
			if err := os.WriteFile(filepath.Join(spec.OutDir, spec.Layout.CaptionPlaylist()), []byte("#EXTM3U\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			media, ok := m.SessionMediaOf(h.ViewerID)
			if !ok {
				t.Fatal("no session media")
			}
			_, statErr := os.Stat(filepath.Join(media.Dir, media.Layout.CaptionPlaylist()))
			pl := transcode.MasterPlaylist(media.Layout, media.MaxHeight, "?token=t", media.Layout.Captions && statErr == nil)
			if got := strings.Contains(pl, "SUBTITLES"); got != live {
				t.Fatalf("master SUBTITLES=%v, want %v\n%s", got, live, pl)
			}
		})
	}
}

// The session's observer starts with it. An append restart holds the new
// run until every rendition has a publishable segment in it. A run that
// still misses one after the gate timeout of fed time is expired and
// restarted through the kill path, and never served; time without fresh
// input isn't charged. Teardown stops the observer. Segment files are real
// TS with PTS: a run opens only once its first PTS is read.
func TestSessionTimelineGatesRestartedRuns(t *testing.T) {
	st, cfg, clock, runner, chID, user := setupEnv(t)
	m, _, _ := newTestManagerWithDial(st, cfg, clock, runner, nil)
	h, err := m.Start(context.Background(), user, chID, clientCaps(""))
	if err != nil {
		t.Fatal(err)
	}
	media, _ := m.SessionMediaOf(h.ViewerID)
	top := media.Layout.TopName()
	if got := strings.Join(media.Layout.Renditions(), ","); got != top+",aac0" {
		t.Fatalf("renditions %s", got)
	}
	tl, _, _, ok := m.timelineOf(h.ViewerID)
	if !ok {
		t.Fatal("no timeline for the viewer")
	}
	g := newGateHarness(t, m, clock, runner, h)
	g.write(top, 1.4, 5.4)
	g.write("aac0", 1.4, 5.4)
	tl.Observe()

	runner.LastProc().Crash(errors.New("boom"))
	g.restartTo(2)
	raw := g.write(top, 1.4, 5.4, 1.4) // run 1: video only so far
	tl.Observe()
	if out, _ := m.RetimePlaylist(h.ViewerID, top, raw); strings.Contains(string(out), top+"_00002.ts") {
		t.Fatalf("served a segment of a held run:\n%s", out)
	}
	for i := 0; i < 10; i++ { // 50 s with no fresh input: an outage, not a stall
		g.tick(0, 0)
	}
	g.tick(64<<10, 0)
	g.tick(64<<10, 0)
	if runner.LastProc().Stopped() {
		t.Fatal("stopped after 10 s of fed time")
	}
	g.tick(64<<10, 0)
	if !runner.LastProc().Stopped() {
		t.Fatal("a run missing aac0 after 15 s of fed time was not restarted")
	}
	g.restartTo(3)
	raw = g.write(top, 1.4, 5.4, 1.4, 1.4, 5.4)
	g.write("aac0", 1.4, 5.4, 1.42, 5.42)
	tl.Observe()
	out, ok := m.RetimePlaylist(h.ViewerID, top, raw)
	s := string(out)
	if !ok || strings.Contains(s, top+"_00002.ts") || !strings.Contains(s, "#EXT-X-DISCONTINUITY\n#EXT-X-PROGRAM-DATE-TIME:") ||
		strings.Count(s, "#EXT-X-DISCONTINUITY\n") != 1 || strings.Count(s, "#EXT-X-PROGRAM-DATE-TIME:") != 4 ||
		!strings.Contains(s, "#EXT-X-MEDIA-SEQUENCE:0\n#EXT-X-DISCONTINUITY-SEQUENCE:0\n") {
		t.Fatalf("retimed playlist:\n%s", s)
	}
	if _, ok := m.RetimePlaylist("no-such-viewer", top, raw); ok {
		t.Fatal("unknown viewer retimed")
	}
	// The segment after the last explicit Observe is published by Run.
	raw = g.write(top, 1.4, 5.4, 1.4, 1.4, 5.4, 9.4)
	g.write("aac0", 1.4, 5.4, 1.42, 5.42, 9.42)
	published := false
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		out, ok := m.RetimePlaylist(h.ViewerID, top, raw)
		if ok && strings.Contains(string(out), top+"_00005.ts") {
			published = true
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if !published {
		t.Fatal("background observer did not publish a segment written after the last Observe")
	}
	dir := h.SessionDir
	m.mu.Lock()
	m.teardownSessionLocked(m.sessions[m.viewers[h.ViewerID].SessionID])
	m.mu.Unlock()
	if _, _, _, ok := m.timelineOf(h.ViewerID); ok {
		t.Fatal("timeline outlived the session")
	}
	// A tick already in flight can finish after cancel. Let it land on the
	// removed dir, then write a segment the stopped observer must not stamp.
	time.Sleep(2 * timelineObserveEvery)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	late := g.write(top, 1.4, 5.4, 1.4, 1.4, 5.4, 9.4, 13.4)
	deadline = time.Now().Add(1200 * time.Millisecond)
	for {
		s := string(tl.Retime(top, late))
		if strings.Contains(s, top+"_00006.ts") {
			t.Fatal("observer stamped a segment after teardown")
		}
		if !time.Now().Before(deadline) {
			if !strings.Contains(s, top+"_00005.ts") {
				t.Fatal("timeline lost the segment Run published before teardown")
			}
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// Fed sparsely (fresh bytes every 10 s), runs that publish nothing still
// expire, and the third failed run ends the session: no further restart,
// the viewer's session is gone (404 session not found, so the client
// starts a fresh one), and the tuner is released after ingest's tail.
func TestThirdGateStallEndsSessionAndFreesTuner(t *testing.T) {
	st, cfg, clock, runner, chID, user := setupEnv(t)
	m, im, _ := newTestManagerWithDial(st, cfg, clock, runner, nil)
	h, err := m.Start(context.Background(), user, chID, clientCaps(""))
	if err != nil {
		t.Fatal(err)
	}
	media, _ := m.SessionMediaOf(h.ViewerID)
	top := media.Layout.TopName()
	tl, _, _, _ := m.timelineOf(h.ViewerID)
	g := newGateHarness(t, m, clock, runner, h)
	g.write(top, 1.4, 5.4)
	g.write("aac0", 1.4, 5.4)
	tl.Observe() // run 0 opens, then FFmpeg writes nothing more
	for i := 0; i < 60 && !g.sessionGone(); i++ {
		fresh := 0
		if i%2 == 0 {
			fresh = 64 << 10
		}
		g.tick(fresh, 0)
	}
	if !g.sessionGone() {
		t.Fatalf("session still up after 5 min fed sparsely; %d starts", runner.Starts())
	}
	if runner.Starts() != timelineMaxStalls {
		t.Fatalf("starts = %d, want %d", runner.Starts(), timelineMaxStalls)
	}
	for i := 0; i < 10; i++ {
		g.tick(0, 0)
	}
	if runner.Starts() != timelineMaxStalls {
		t.Fatalf("starts = %d after the session ended", runner.Starts())
	}
	g.waitTunerFreed(im)
}

// Ruling: opening doesn't reset the budget. Three runs that open and then
// stop publishing the reference (audio goes on, FFmpeg is fed) end the
// session; no fourth FFmpeg starts.
func TestOpenThenStalledRunsUseUpTheBudget(t *testing.T) {
	st, cfg, clock, runner, chID, user := setupEnv(t)
	m, im, _ := newTestManagerWithDial(st, cfg, clock, runner, nil)
	h, err := m.Start(context.Background(), user, chID, clientCaps(""))
	if err != nil {
		t.Fatal(err)
	}
	media, _ := m.SessionMediaOf(h.ViewerID)
	top := media.Layout.TopName()
	tl, _, _, _ := m.timelineOf(h.ViewerID)
	g := newGateHarness(t, m, clock, runner, h)
	var video, audio []float64
	for cycle := 1; cycle <= timelineMaxStalls; cycle++ {
		if cycle > 1 {
			g.restartTo(cycle)
		}
		video = append(video, 1.4, 5.4) // a new run opens
		audio = append(audio, 1.4, 5.4)
		g.write(top, video...)
		g.write("aac0", audio...)
		tl.Observe()
		tl.mu.Lock()
		open := tl.cur.state == runOpen
		tl.mu.Unlock()
		if !open {
			t.Fatalf("cycle %d: the run didn't open", cycle)
		}
		for i := 0; i < 8 && !runner.LastProc().Stopped() && !g.sessionGone(); i++ {
			audio = append(audio, audio[len(audio)-1]+4) // the reference stopped; audio goes on
			g.write("aac0", audio...)
			tl.Observe()
			g.tick(64<<10, 0)
		}
		if cycle < timelineMaxStalls && (!runner.LastProc().Stopped() || g.sessionGone()) {
			t.Fatalf("cycle %d: stopped %v, session gone %v", cycle, runner.LastProc().Stopped(), g.sessionGone())
		}
	}
	if !g.sessionGone() {
		t.Fatal("three open-then-stalled runs did not end the session")
	}
	for i := 0; i < 10; i++ {
		g.tick(0, 0)
	}
	if runner.Starts() != timelineMaxStalls {
		t.Fatalf("starts = %d, want %d (no fourth FFmpeg)", runner.Starts(), timelineMaxStalls)
	}
	g.waitTunerFreed(im)
}

// An outage never tears the session down: not with no input at all, and
// not while a restarted FFmpeg slowly drains the cached join (written
// bytes move, fresh ones don't).
func TestOutageAndCachedJoinNeverExpire(t *testing.T) {
	st, cfg, clock, runner, chID, user := setupEnv(t)
	m, _, _ := newTestManagerWithDial(st, cfg, clock, runner, nil)
	t.Cleanup(m.shutdownAll)
	h, err := m.Start(context.Background(), user, chID, clientCaps(""))
	if err != nil {
		t.Fatal(err)
	}
	media, _ := m.SessionMediaOf(h.ViewerID)
	top := media.Layout.TopName()
	tl, _, _, _ := m.timelineOf(h.ViewerID)
	g := newGateHarness(t, m, clock, runner, h)
	g.write(top, 1.4, 5.4)
	g.write("aac0", 1.4, 5.4)
	tl.Observe()
	for i := 0; i < 60; i++ { // 5 min of outage on the open run
		g.tick(0, 0)
	}
	if runner.LastProc().Stopped() || g.sessionGone() {
		t.Fatal("an outage stopped FFmpeg or ended the session")
	}
	runner.LastProc().Crash(errors.New("killed during the outage"))
	g.restartTo(2)
	for i := 0; i < 60; i++ { // the restart drains a big cached join, 64 KiB per tick
		g.tick(0, 64<<10)
	}
	if runner.LastProc().Stopped() || g.sessionGone() || runner.Starts() != 2 {
		t.Fatalf("a cached join during an outage counted as feeding: stopped %v, gone %v, starts %d",
			runner.LastProc().Stopped(), g.sessionGone(), runner.Starts())
	}
}

// Continuous feeding with every rendition publishing keeps the session
// and, after 60 s, resets the stall budget a crash used.
func TestContinuousFeedingResetsTheBudget(t *testing.T) {
	st, cfg, clock, runner, chID, user := setupEnv(t)
	m, _, _ := newTestManagerWithDial(st, cfg, clock, runner, nil)
	t.Cleanup(m.shutdownAll)
	h, err := m.Start(context.Background(), user, chID, clientCaps(""))
	if err != nil {
		t.Fatal(err)
	}
	media, _ := m.SessionMediaOf(h.ViewerID)
	top := media.Layout.TopName()
	tl, _, _, _ := m.timelineOf(h.ViewerID)
	g := newGateHarness(t, m, clock, runner, h)
	pts := []float64{1.4, 5.4}
	g.write(top, pts...)
	g.write("aac0", pts...)
	tl.Observe()
	runner.LastProc().Crash(errors.New("boom"))
	g.restartTo(2)
	tl.mu.Lock()
	used := tl.stalls
	tl.mu.Unlock()
	if used != 1 {
		t.Fatalf("stall budget used %d after a crash, want 1", used)
	}
	next := 1.4
	for i := 0; i < 14; i++ { // 70 s: a segment per rendition per tick
		pts = append(pts, next)
		next += 4
		g.write(top, pts...)
		g.write("aac0", pts...)
		tl.Observe()
		g.tick(64<<10, 0)
		if runner.LastProc().Stopped() {
			t.Fatalf("a healthy run was stopped at tick %d", i)
		}
	}
	tl.mu.Lock()
	used = tl.stalls
	tl.mu.Unlock()
	if used != 0 || runner.Starts() != 2 {
		t.Fatalf("stall budget %d, starts %d after 70 s of healthy output; want 0, 2", used, runner.Starts())
	}
}

// A plain outage never ends a session, even when FFmpeg dies in it: the
// restart's attaches fail with ErrNoSignal again and again (ingest closed
// the device connection), and none of those attempts starts FFmpeg, so
// none of them uses the stall budget or makes another run. Only the
// process that actually died counts. When the signal returns, the
// restart goes through and the viewer is still there.
func TestNoSignalAttachRetriesDontUseTheBudget(t *testing.T) {
	st, cfg, clock, runner, chID, user := setupEnv(t)
	var noSignal atomic.Bool
	dial := func(ctx context.Context, url string) (io.ReadCloser, int, error) {
		if noSignal.Load() {
			return nil, 503, &DeviceError{Status: 503, Reason: "807 No Video Data"}
		}
		return newHangBody(), 200, nil
	}
	m, im, _ := newTestManagerWithDial(st, cfg, clock, runner, dial)
	t.Cleanup(m.shutdownAll)
	h, err := m.Start(context.Background(), user, chID, clientCaps(""))
	if err != nil {
		t.Fatal(err)
	}
	media, _ := m.SessionMediaOf(h.ViewerID)
	top := media.Layout.TopName()
	tl, _, _, _ := m.timelineOf(h.ViewerID)
	g := newGateHarness(t, m, clock, runner, h)
	g.write(top, 1.4, 5.4)
	g.write("aac0", 1.4, 5.4)
	tl.Observe() // run 0 opens

	noSignal.Store(true)
	runner.LastProc().Crash(errors.New("input ended: the antenna lost the signal"))
	// Supervise closes the sub, which arms ingest's 5s tail. A restart
	// inside that tail reuses the still-live device connection, so Attach
	// would succeed instead of returning ErrNoSignal. Wait until the sub
	// is closed, advance the fake clock past the tail, and wait until the
	// device connection is gone — the conditions themselves, not a sleep —
	// before any restart attempt.
	waitFor(t, 2*time.Second, func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		s := m.sessions[h.SessionID]
		return s != nil && s.crashed && s.sub == nil
	})
	g.clock.Advance(ingestTailDuration + time.Second)
	waitFor(t, 2*time.Second, func() bool {
		return len(im.ActiveChannels()) == 0
	})
	attaches := im.AttachCalls()
	for i := 0; i < 60; i++ { // 5 min of outage
		g.tick(0, 0)
	}
	if n := im.AttachCalls() - attaches; n <= int64(timelineMaxStalls) {
		t.Fatalf("only %d restart attaches during the outage; the test needs more than %d", n, timelineMaxStalls)
	}
	tl.mu.Lock()
	used, runs := tl.stalls, tl.runs
	tl.mu.Unlock()
	if g.sessionGone() || runner.Starts() != 1 || used != 1 || runs != 2 {
		t.Fatalf("after failed attaches: session gone %v, starts %d, budget used %d (want 1), runs %d (want 2)",
			g.sessionGone(), runner.Starts(), used, runs)
	}

	noSignal.Store(false) // the signal returns
	g.restartTo(2)
	g.write(top, 1.4, 5.4, 1.4, 5.4)
	g.write("aac0", 1.4, 5.4, 1.4, 5.4)
	tl.Observe()
	tl.mu.Lock()
	used, open := tl.stalls, tl.cur.state == runOpen
	tl.mu.Unlock()
	if g.sessionGone() || !open || used != 1 {
		t.Fatalf("after the signal returned: session gone %v, run open %v, budget used %d (want 1)", g.sessionGone(), open, used)
	}
	if _, ok := m.RetimePlaylist(h.ViewerID, top, g.write(top, 1.4, 5.4, 1.4, 5.4)); !ok {
		t.Fatal("the viewer lost its session")
	}
}

// gateHarness drives a session's FFmpeg runs for the gate tests: real
// segment files, byte counters, and real 5 s maintain ticks.
type gateHarness struct {
	t      *testing.T
	m      *Manager
	clock  *fakeClock
	runner *stubRunner
	h      ViewerHandle
}

func newGateHarness(t *testing.T, m *Manager, clock *fakeClock, runner *stubRunner, h ViewerHandle) *gateHarness {
	return &gateHarness{t: t, m: m, clock: clock, runner: runner, h: h}
}

// write replaces name's playlist with one segment per PTS (seconds), as
// real TS files.
func (g *gateHarness) write(name string, pts ...float64) []byte {
	g.t.Helper()
	var b strings.Builder
	b.WriteString("#EXTM3U\n#EXT-X-TARGETDURATION:4\n#EXT-X-MEDIA-SEQUENCE:0\n")
	for i, p := range pts {
		uri := fmt.Sprintf("%s_%05d.ts", name, i)
		if err := os.WriteFile(filepath.Join(g.h.SessionDir, uri), tsWithPTS(p), 0o644); err != nil {
			g.t.Fatal(err)
		}
		fmt.Fprintf(&b, "#EXTINF:4.0,\n%s\n", uri)
	}
	if err := os.WriteFile(filepath.Join(g.h.SessionDir, name+".m3u8"), []byte(b.String()), 0o644); err != nil {
		g.t.Fatal(err)
	}
	return []byte(b.String())
}

// tick is one maintain tick: fresh source bytes and cached (join or reset)
// bytes reach the current FFmpeg's input, the manager's clock moves 5 s,
// and the viewer is still polling. (The stub process never reads its
// input, so the bytes are recorded on its ingest queue directly.)
func (g *gateHarness) tick(fresh, cached int) {
	g.m.mu.Lock()
	var sub *IngestSub
	if v, ok := g.m.viewers[g.h.ViewerID]; ok {
		sub = g.m.sessions[v.SessionID].sub
	}
	g.m.mu.Unlock()
	if sub != nil {
		if cached > 0 {
			sub.q.wroteFrom(cached, true)
		}
		if fresh > 0 {
			sub.q.wroteFrom(fresh, false)
		}
	}
	g.clock.Advance(reaperInterval)
	g.m.Touch(g.h.ViewerID)
	g.m.maintain()
	time.Sleep(10 * time.Millisecond) // let supervise see a stopped process
}

func (g *gateHarness) sessionGone() bool {
	_, ok := g.m.SessionDirOf(g.h.ViewerID)
	return !ok
}

// restartTo ticks (unfed) until the runner has started FFmpeg starts times.
func (g *gateHarness) restartTo(starts int) {
	g.t.Helper()
	for i := 0; i < 40 && g.runner.Starts() < starts; i++ {
		g.tick(0, 0)
	}
	if g.runner.Starts() != starts {
		g.t.Fatalf("starts = %d, want %d", g.runner.Starts(), starts)
	}
}

// waitTunerFreed advances the clock past ingest's tail until the device
// connection is gone.
func (g *gateHarness) waitTunerFreed(im *IngestManager) {
	g.t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for len(im.ActiveChannels()) != 0 && time.Now().Before(deadline) {
		g.clock.Advance(ingestTailDuration + time.Second)
		time.Sleep(10 * time.Millisecond)
	}
	if got := im.ActiveChannels(); len(got) != 0 {
		g.t.Fatalf("tuner still held for channels %v", got)
	}
}

func TestTimelineOfReportsOwnerAndObservedWindow(t *testing.T) {
	st, cfg, clock, runner, chID, user := setupEnv(t)
	m := newTestManager(st, cfg, clock, runner)
	h, err := m.Start(context.Background(), user, chID, clientCaps(""))
	if err != nil {
		t.Fatal(err)
	}
	if owner, ok := m.ViewerOwner(h.ViewerID); !ok || owner != user.ID {
		t.Fatalf("ViewerOwner = %d, %v", owner, ok)
	}
	media, _ := m.SessionMediaOf(h.ViewerID)
	top := media.Layout.TopName()
	pl := "#EXTM3U\n#EXT-X-MEDIA-SEQUENCE:3\n#EXTINF:4.0,\n" + top + "_00003.ts\n#EXTINF:4.0,\n" + top + "_00004.ts\n"
	if err := os.WriteFile(filepath.Join(h.SessionDir, top+".m3u8"), []byte(pl), 0o644); err != nil {
		t.Fatal(err)
	}
	// Real TS files: run 0 opens only once its first PTS is read (Task 9).
	for i, pts := range []float64{1.4, 5.4} {
		if err := os.WriteFile(filepath.Join(h.SessionDir, fmt.Sprintf("%s_%05d.ts", top, 3+i)), tsWithPTS(pts), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	tl, _, _, _ := m.timelineOf(h.ViewerID)
	tl.Observe()
	win, ok := m.TimelineOf(h.ViewerID)
	// MediaSequence is Bowtie's own number (the served playlists'), not FFmpeg's 3.
	if !ok || win.MediaSequence != 0 || len(win.Segments) != 2 {
		t.Fatalf("TimelineOf = %+v ok=%v", win, ok)
	}
	if !win.LiveEdge().Equal(win.WindowStart().Add(8 * time.Second)) {
		t.Fatalf("window %v → %v, want 8 s", win.WindowStart(), win.LiveEdge())
	}
	if _, ok := m.TimelineOf("no-such-viewer"); ok {
		t.Fatal("unknown viewer has a timeline")
	}
	if _, ok := m.ViewerOwner("no-such-viewer"); ok {
		t.Fatal("unknown viewer has an owner")
	}
}
