package dvr

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/ajthom90/bowtie/server/internal/store"
)

func TestWriteBIFLayout(t *testing.T) {
	frames := [][]byte{[]byte("one"), []byte("two!"), []byte("3")}
	var buf bytes.Buffer
	if err := WriteBIF(&buf, frames, 10); err != nil {
		t.Fatal(err)
	}
	b := buf.Bytes()
	le := binary.LittleEndian
	if !bytes.Equal(b[:8], bifMagic) {
		t.Fatalf("magic % x", b[:8])
	}
	if v, n, mult := le.Uint32(b[8:]), le.Uint32(b[12:]), le.Uint32(b[16:]); v != 0 || n != 3 || mult != 1000 {
		t.Fatalf("header version=%d images=%d multiplier=%d", v, n, mult)
	}
	for _, z := range b[20:64] {
		if z != 0 {
			t.Fatal("reserved bytes not zero")
		}
	}
	type entry struct{ ts, off uint32 }
	var idx []entry
	for i := 0; i < 4; i++ {
		p := 64 + 8*i
		idx = append(idx, entry{le.Uint32(b[p:]), le.Uint32(b[p+4:])})
	}
	data := uint32(64 + 8*4)
	want := []entry{{0, data}, {10, data + 3}, {20, data + 7}, {0xFFFFFFFF, data + 8}}
	for i := range want {
		if idx[i] != want[i] {
			t.Fatalf("index %d = %+v, want %+v", i, idx[i], want[i])
		}
	}
	for i, f := range frames {
		if got := b[idx[i].off:idx[i+1].off]; !bytes.Equal(got, f) {
			t.Fatalf("frame %d = %q", i, got)
		}
	}
	if uint32(len(b)) != idx[3].off {
		t.Fatalf("file is %d bytes, index ends at %d", len(b), idx[3].off)
	}
}

func TestWriteBIFRejectsZeroInterval(t *testing.T) {
	if err := WriteBIF(&bytes.Buffer{}, nil, 0); err == nil {
		t.Fatal("want an error")
	}
}

type fakeThumbnailer struct {
	calls chan string
	err   error
}

func (f fakeThumbnailer) Thumbnails(_ context.Context, hlsDir, out string) error {
	f.calls <- hlsDir
	if f.err != nil {
		return f.err
	}
	return os.WriteFile(out, []byte("BIF"), 0o644)
}

func readyRecording(t *testing.T, st *store.Store, ch store.Channel, dir string) store.Recording {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, hlsDir), 0o755); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	id, err := st.CreateRecording(store.Recording{UserID: 1, ChannelID: ch.ID, Title: "Show", Start: now.Add(-2 * time.Hour), Stop: now.Add(-time.Hour), State: store.RecScheduled, CreatedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	r, _ := st.RecordingByID(id)
	r.State, r.Dir = store.RecReady, dir
	if err := st.UpdateRecording(r); err != nil {
		t.Fatal(err)
	}
	return r
}

func TestEnsureThumbnailsWritesOnceAndSkipsFailures(t *testing.T) {
	e := newEnv(t)
	st := e.st
	calls := make(chan string, 4)
	s := New(Deps{Store: st, Dir: t.TempDir(), Thumbnailer: fakeThumbnailer{calls: calls}})
	defer s.Shutdown()
	r := readyRecording(t, st, e.chans["5.1"], filepath.Join(s.deps.Dir, "1-show"))

	s.EnsureThumbnails(r.ID)
	select {
	case dir := <-calls:
		if dir != PlaylistDir(r) {
			t.Fatalf("thumbnailer got %s", dir)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("thumbnailer never ran")
	}
	waitFor(t, func() bool { return HasThumbs(r) })
	if _, err := os.Stat(ThumbsPath(r) + ".tmp"); !os.IsNotExist(err) {
		t.Fatal("tmp file left behind")
	}
	s.EnsureThumbnails(r.ID) // already there: no second run
	select {
	case <-calls:
		t.Fatal("ran again for a recording that has thumbnails")
	case <-time.After(200 * time.Millisecond):
	}

	failing := New(Deps{Store: st, Dir: t.TempDir(), Thumbnailer: fakeThumbnailer{calls: calls, err: errors.New("boom")}})
	defer failing.Shutdown()
	r2 := readyRecording(t, st, e.chans["9.1"], filepath.Join(failing.deps.Dir, "2-show"))
	failing.EnsureThumbnails(r2.ID)
	<-calls
	waitFor(t, func() bool {
		failing.mu.Lock()
		defer failing.mu.Unlock()
		return failing.thumbFailed[r2.ID]
	})
	failing.EnsureThumbnails(r2.ID) // failed once: not retried
	select {
	case <-calls:
		t.Fatal("retried a failed recording")
	case <-time.After(200 * time.Millisecond):
	}
	if HasThumbs(r2) {
		t.Fatal("thumbs after a failure")
	}
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatal("timed out")
		}
		time.Sleep(10 * time.Millisecond)
	}
}
