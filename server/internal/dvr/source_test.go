package dvr

import (
	"context"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"

	"github.com/ajthom90/bowtie/server/internal/store"
	"github.com/ajthom90/bowtie/server/internal/stream"
)

// oneTuner is a device with a single tuner: a second open stream gets 503.
type oneTuner struct {
	mu   sync.Mutex
	busy bool
}

type tunerBody struct {
	t    *oneTuner
	done chan struct{}
	once sync.Once
}

func (b *tunerBody) Read([]byte) (int, error) { <-b.done; return 0, io.EOF }
func (b *tunerBody) Close() error {
	b.once.Do(func() {
		b.t.mu.Lock()
		b.t.busy = false
		b.t.mu.Unlock()
		close(b.done)
	})
	return nil
}

func (t *oneTuner) dial(context.Context, string) (io.ReadCloser, int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.busy {
		return io.NopCloser(strings.NewReader("busy")), 503, nil
	}
	t.busy = true
	return &tunerBody{t: t, done: make(chan struct{})}, 200, nil
}

func TestIngestSourceReclaimsIdleTuner(t *testing.T) {
	tuner := &oneTuner{}
	im := stream.NewIngestManager(tuner.dial)
	defer im.Shutdown()
	url := func(ch store.Channel) (string, error) { return "http://dev/auto/v" + ch.GuideNumber, nil }

	// A live channel nobody watches any more: its stream sits in the close tail.
	sub, err := im.Attach(context.Background(), 1, "http://dev/auto/v5.1")
	if err != nil {
		t.Fatal(err)
	}
	_ = sub.Close()

	ch := store.Channel{ID: 2, GuideNumber: "7.1"}
	without := IngestSource{Ingest: im, StreamURL: url}
	if _, err := without.Open(context.Background(), ch); !errors.Is(err, stream.ErrTunersBusy) {
		t.Fatalf("without Reclaim: err = %v, want ErrTunersBusy", err)
	}

	calls := 0
	src := IngestSource{Ingest: im, StreamURL: url, Reclaim: func() int { calls++; return im.ReleaseIdle() }}
	rc, err := src.Open(context.Background(), ch)
	if err != nil {
		t.Fatalf("Open with Reclaim: %v", err)
	}
	defer func() { _ = rc.Close() }()
	if calls != 1 {
		t.Fatalf("Reclaim calls = %d, want 1", calls)
	}
}
