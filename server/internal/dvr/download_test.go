package dvr

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ajthom90/bowtie/server/internal/store"
)

// fakeRemuxer writes "MP4" after release is closed (nil: at once).
type fakeRemuxer struct {
	mu      sync.Mutex
	release chan struct{}
	fail    error
	calls   int
}

func (f *fakeRemuxer) Remux(ctx context.Context, hlsDir, out string, dur time.Duration, progress func(float64)) error {
	f.mu.Lock()
	f.calls++
	rel, fail := f.release, f.fail
	f.mu.Unlock()
	progress(0.5)
	if rel != nil {
		select {
		case <-rel:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if fail != nil {
		return fail
	}
	return os.WriteFile(out, []byte("MP4"), 0o644)
}

func (e *env) downloadService(t *testing.T, rm Remuxer, free int64) *Service {
	e.svc.Shutdown()
	t.Cleanup(func() { e.svc.Shutdown() })
	e.svc = New(Deps{Store: e.st, Source: e.src, Converter: e.conv, Dir: e.dir, Clock: e.clock.Now,
		RetryEvery: 5 * time.Millisecond, Remuxer: rm,
		FreeBytes: func(string) (int64, error) { return free, nil }})
	return e.svc
}

func (e *env) readyRecording(t *testing.T) store.Recording {
	t.Helper()
	r := e.schedule(t, "5.1", t0.Add(time.Hour), t0.Add(2*time.Hour))
	r.State, r.Dir, r.DurationSec, r.SizeBytes = store.RecReady, filepath.Join(e.dir, "rec"), 60, 1000
	if err := os.MkdirAll(PlaylistDir(r), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := e.st.UpdateRecording(r); err != nil {
		t.Fatal(err)
	}
	return r
}

func waitDownload(t *testing.T, s *Service, r store.Recording, want string) DownloadStatus {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		st, err := s.PrepareDownload(r, DownloadOriginal)
		if err == nil && st.State == want {
			return st
		}
		if time.Now().After(deadline) {
			t.Fatalf("download state %+v (err %v), want %s", st, err, want)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func TestPrepareDownloadThenServe(t *testing.T) {
	e := newEnv(t)
	rm := &fakeRemuxer{release: make(chan struct{})}
	s := e.downloadService(t, rm, 1<<40)
	r := e.readyRecording(t)

	if _, err := s.DownloadFile(r, DownloadOriginal); err == nil {
		t.Fatal("served before prepared")
	}
	st, err := s.PrepareDownload(r, DownloadOriginal)
	if err != nil || st.State != DownloadPreparing {
		t.Fatalf("first: %+v %v", st, err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for st.Progress != 0.5 {
		if st.State != DownloadPreparing || time.Now().After(deadline) {
			t.Fatalf("progress %+v", st)
		}
		time.Sleep(2 * time.Millisecond)
		st, _ = s.PrepareDownload(r, DownloadOriginal)
	}
	close(rm.release)
	st = waitDownload(t, s, r, DownloadReady)
	if st.SizeBytes != 3 {
		t.Fatalf("size %d", st.SizeBytes)
	}
	path, err := s.DownloadFile(r, DownloadOriginal)
	if err != nil || filepath.Base(path) != "original.mp4" {
		t.Fatalf("file %q %v", path, err)
	}
	if _, err := os.Stat(path + ".tmp"); !os.IsNotExist(err) {
		t.Fatalf("tmp left behind: %v", err)
	}
	// Asking again reuses the copy.
	if st, _ := s.PrepareDownload(r, DownloadOriginal); st.State != DownloadReady || rm.calls != 1 {
		t.Fatalf("again: %+v, %d remuxes", st, rm.calls)
	}
}

func TestPrepareDownloadChecks(t *testing.T) {
	e := newEnv(t)
	r := e.readyRecording(t)
	if _, err := e.svc.PrepareDownload(r, DownloadOriginal); !errors.Is(err, ErrDownloadsOff) {
		t.Fatalf("no remuxer: %v", err)
	}
	s := e.downloadService(t, &fakeRemuxer{}, 1<<40)
	if _, err := s.PrepareDownload(r, "small"); !errors.Is(err, ErrBadQuality) {
		t.Fatalf("quality: %v", err)
	}
	pending := r
	pending.State = store.RecConverting
	if _, err := s.PrepareDownload(pending, DownloadOriginal); !errors.Is(err, ErrNotReady) {
		t.Fatalf("not ready: %v", err)
	}
	s = e.downloadService(t, &fakeRemuxer{}, diskFloor+500) // recording is 1000 bytes
	if _, err := s.PrepareDownload(r, DownloadOriginal); !errors.Is(err, ErrNoSpace) {
		t.Fatalf("no space: %v", err)
	}
}

// A failure is reported once; the next request tries again.
func TestPrepareDownloadFailureRetries(t *testing.T) {
	e := newEnv(t)
	rm := &fakeRemuxer{fail: errors.New("boom")}
	s := e.downloadService(t, rm, 1<<40)
	r := e.readyRecording(t)
	st := waitDownload(t, s, r, DownloadFailed)
	if st.Error == "" || strings.Contains(st.Error, "boom") {
		t.Fatalf("error %q (FFmpeg's text stays in the log)", st.Error)
	}
	rm.mu.Lock()
	rm.fail = nil
	rm.mu.Unlock()
	waitDownload(t, s, r, DownloadReady)
	if rm.calls != 2 {
		t.Fatalf("remuxes %d", rm.calls)
	}
}

// Deleting the recording stops its remux.
func TestDeleteStopsDownload(t *testing.T) {
	e := newEnv(t)
	rm := &fakeRemuxer{release: make(chan struct{})}
	s := e.downloadService(t, rm, 1<<40)
	r := e.readyRecording(t)
	waitDownload(t, s, r, DownloadPreparing)
	done := make(chan error, 1)
	go func() { done <- s.Delete(r.ID) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("delete hung")
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		s.mu.Lock()
		n := len(s.downloads)
		s.mu.Unlock()
		if n == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("job not cleared")
		}
		time.Sleep(2 * time.Millisecond)
	}
	if _, err := os.Stat(r.Dir); !os.IsNotExist(err) {
		t.Fatalf("folder still there: %v", err)
	}
}

func TestPruneDownloads(t *testing.T) {
	e := newEnv(t)
	s := e.downloadService(t, &fakeRemuxer{}, 1<<40)
	r := e.readyRecording(t)
	waitDownload(t, s, r, DownloadReady)
	path := downloadPath(r, DownloadOriginal)

	s.pruneDownloads(false) // fresh: kept
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("fresh copy removed: %v", err)
	}
	old := time.Now().Add(-DownloadKeep - time.Hour)
	_ = os.Chtimes(usedMarker(path), old, old)
	e.clock.Set(time.Now())
	s.pruneDownloads(false)
	if _, err := os.Stat(filepath.Dir(path)); !os.IsNotExist(err) {
		t.Fatalf("stale copy kept: %v", err)
	}
	if _, err := os.Stat(PlaylistDir(r)); err != nil {
		t.Fatalf("recording itself touched: %v", err)
	}

	waitDownload(t, s, r, DownloadReady)
	s.pruneDownloads(true)
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("low disk: copy kept: %v", err)
	}
}
