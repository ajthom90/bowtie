package stream

import (
	"context"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ajthom90/bowtie/server/internal/store"
)

// tunerPool is a fake device with a fixed number of tuners: a dial past the
// limit answers 503 until an open stream is closed.
type tunerPool struct {
	mu    sync.Mutex
	limit int
	open  map[string]int // url -> open streams
}

func newTunerPool(limit int) *tunerPool {
	return &tunerPool{limit: limit, open: map[string]int{}}
}

func (p *tunerPool) inUse() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	n := 0
	for _, c := range p.open {
		n += c
	}
	return n
}

func (p *tunerPool) dial(_ context.Context, url string) (io.ReadCloser, int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	n := 0
	for _, c := range p.open {
		n += c
	}
	if n >= p.limit {
		return io.NopCloser(strings.NewReader("all tuners in use")), 503, nil
	}
	p.open[url]++
	b := newHangBody()
	return &poolBody{hangBody: b, release: func() {
		p.mu.Lock()
		p.open[url]--
		p.mu.Unlock()
	}}, 200, nil
}

type poolBody struct {
	*hangBody
	once    sync.Once
	release func()
}

func (b *poolBody) Close() error {
	b.once.Do(b.release)
	return b.hangBody.Close()
}

// addSecondChannel adds and enables guide number 7.1 next to setupEnv's 5.1.
func addSecondChannel(t *testing.T, st *store.Store) int64 {
	t.Helper()
	if err := st.SyncLineup("dev1", []store.Channel{
		{DeviceID: "dev1", GuideNumber: "5.1", Name: "NEWS"},
		{DeviceID: "dev1", GuideNumber: "7.1", Name: "SPORTS"},
	}); err != nil {
		t.Fatalf("SyncLineup: %v", err)
	}
	chans, err := st.ListChannels(false)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range chans {
		if c.GuideNumber == "7.1" {
			if err := st.UpdateChannel(c.ID, true, ""); err != nil {
				t.Fatal(err)
			}
			return c.ID
		}
	}
	t.Fatal("channel 7.1 missing")
	return 0
}

// A viewer who changes channel on a one-tuner device: the old channel's
// session is in its empty grace and still holds the tuner. The new start
// frees it and succeeds instead of reporting "all tuners in use".
func TestStartReclaimsTunerFromViewerlessSession(t *testing.T) {
	st, cfg, clock, runner, ch1, user := setupEnv(t)
	ch2 := addSecondChannel(t, st)
	pool := newTunerPool(1)
	m, _, _ := newTestManagerWithDial(st, cfg, clock, runner, pool.dial)

	h1, err := m.Start(context.Background(), user, ch1, clientCaps(""))
	if err != nil {
		t.Fatalf("Start ch1: %v", err)
	}
	m.StopViewer(h1.ViewerID) // left the channel; session enters empty grace

	h2, err := m.Start(context.Background(), user, ch2, clientCaps(""))
	if err != nil {
		t.Fatalf("Start ch2 should reclaim the idle tuner: %v", err)
	}
	sessions := m.Sessions()
	if len(sessions) != 1 || sessions[0].ID != h2.SessionID {
		t.Fatalf("want only the ch2 session, got %+v", sessions)
	}
	if got := pool.inUse(); got != 1 {
		t.Fatalf("tuners in use = %d, want 1", got)
	}
}

// The same, when the old session is already gone and only the ingest's
// post-close tail holds the tuner.
func TestStartReclaimsTunerFromIngestTail(t *testing.T) {
	st, cfg, clock, runner, ch1, user := setupEnv(t)
	ch2 := addSecondChannel(t, st)
	pool := newTunerPool(1)
	m, im, _ := newTestManagerWithDial(st, cfg, clock, runner, pool.dial)

	h1, err := m.Start(context.Background(), user, ch1, clientCaps(""))
	if err != nil {
		t.Fatalf("Start ch1: %v", err)
	}
	m.Terminate(h1.SessionID) // session gone; device stream in its 5 s tail
	if len(im.ActiveChannels()) != 1 {
		t.Fatalf("ingest tail should still hold ch1")
	}

	if _, err := m.Start(context.Background(), user, ch2, clientCaps("")); err != nil {
		t.Fatalf("Start ch2 should reclaim the tail's tuner: %v", err)
	}
	if got := pool.inUse(); got != 1 {
		t.Fatalf("tuners in use = %d, want 1", got)
	}
}

// Someone still watching keeps their tuner: the start reports busy.
func TestStartDoesNotReclaimWatchedSession(t *testing.T) {
	st, cfg, clock, runner, ch1, user := setupEnv(t)
	ch2 := addSecondChannel(t, st)
	pool := newTunerPool(1)
	m, _, _ := newTestManagerWithDial(st, cfg, clock, runner, pool.dial)

	h1, err := m.Start(context.Background(), user, ch1, clientCaps(""))
	if err != nil {
		t.Fatalf("Start ch1: %v", err)
	}
	_, err = m.Start(context.Background(), user, ch2, clientCaps(""))
	if !errors.Is(err, ErrTunersBusy) {
		t.Fatalf("err = %v, want ErrTunersBusy", err)
	}
	if !m.Touch(h1.ViewerID) {
		t.Fatal("the ch1 viewer must keep watching")
	}
	if len(m.Sessions()) != 1 {
		t.Fatalf("ch1 session must survive, got %d sessions", len(m.Sessions()))
	}
}

// ReclaimIdleTuners keeps a device stream that a non-session subscriber
// (a DVR capture) still reads.
func TestReclaimKeepsSubscribedIngest(t *testing.T) {
	st, cfg, clock, runner, ch1, _ := setupEnv(t)
	pool := newTunerPool(2)
	m, im, _ := newTestManagerWithDial(st, cfg, clock, runner, pool.dial)

	sub, err := im.Attach(context.Background(), ch1, "http://dev/auto/v5.1")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sub.Close() }()
	if n := m.ReclaimIdleTuners(); n != 0 {
		t.Fatalf("reclaimed %d, want 0", n)
	}
	if got := pool.inUse(); got != 1 {
		t.Fatalf("tuners in use = %d, want 1", got)
	}
}

// A channel released while idle can be attached again (a fresh device dial).
func TestAttachAfterReleaseIdle(t *testing.T) {
	pool := newTunerPool(1)
	clock := newFakeClock(time.Date(2026, 8, 4, 12, 0, 0, 0, time.UTC))
	im, cd := newManagerIngest(clock, pool.dial)

	sub, err := im.Attach(context.Background(), 1, "http://dev/auto/v5.1")
	if err != nil {
		t.Fatal(err)
	}
	_ = sub.Close()
	if n := im.ReleaseIdle(); n != 1 {
		t.Fatalf("ReleaseIdle = %d, want 1", n)
	}
	if len(im.ActiveChannels()) != 0 || pool.inUse() != 0 {
		t.Fatalf("device stream should be closed")
	}
	sub, err = im.Attach(context.Background(), 1, "http://dev/auto/v5.1")
	if err != nil {
		t.Fatalf("re-Attach: %v", err)
	}
	defer func() { _ = sub.Close() }()
	if cd.DialCalls() != 2 {
		t.Fatalf("DialCalls = %d, want 2", cd.DialCalls())
	}
}
