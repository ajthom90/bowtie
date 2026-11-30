package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ajthom90/bowtie/server/internal/dvr"
	"github.com/ajthom90/bowtie/server/internal/store"
)

type mp4Remuxer struct{ body string }

func (m mp4Remuxer) Remux(_ context.Context, _, out string, _ time.Duration, progress func(float64)) error {
	progress(0.5)
	return os.WriteFile(out, []byte(m.body), 0o644)
}

type downloadResp struct {
	State       string  `json:"state"`
	Quality     string  `json:"quality"`
	Progress    float64 `json:"progress"`
	URL         string  `json:"url"`
	SizeBytes   int64   `json:"sizeBytes"`
	FileName    string  `json:"fileName"`
	DurationSec int     `json:"durationSec"`
	PositionSec int     `json:"positionSec"`
	Error       string  `json:"error"`
}

func (e *dvrEnv) readyRecording(t *testing.T, title, rating string) int64 {
	t.Helper()
	id, err := e.st.CreateRecording(store.Recording{UserID: e.aliceID, ChannelID: e.ids["9.1"], ChannelName: "9.1 B",
		Title: title, Subtitle: "Pilot", Rating: rating, Start: time.Date(2026, 11, 28, 20, 0, 0, 0, time.Local),
		Stop: time.Date(2026, 11, 28, 21, 0, 0, 0, time.Local), State: store.RecScheduled, CreatedAt: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	r, _ := e.st.RecordingByID(id)
	r.State, r.Dir, r.DurationSec, r.SizeBytes = store.RecReady, filepath.Join(e.dir, fmt.Sprint(id)), 1800, 10
	if err := os.MkdirAll(dvr.PlaylistDir(r), 0o755); err != nil {
		t.Fatal(err)
	}
	_ = e.st.UpdateRecording(r)
	return id
}

func (e *dvrEnv) prepareUntilReady(t *testing.T, id int64, hdr map[string]string) downloadResp {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		rr := doJSON(t, e.h, "POST", fmt.Sprintf("/api/v1/recordings/%d/download", id), map[string]string{"quality": "original"}, hdr)
		var d downloadResp
		if rr.Code != http.StatusOK || json.Unmarshal(rr.Body.Bytes(), &d) != nil {
			t.Fatalf("prepare %d %s", rr.Code, rr.Body.String())
		}
		if d.State == "ready" {
			return d
		}
		if d.State != "preparing" || time.Now().After(deadline) {
			t.Fatalf("prepare: %+v", d)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func TestDownloadRecordingMP4(t *testing.T) {
	body := strings.Repeat("0123456789", 100)
	e := newDVREnvWith(t, func(d *dvr.Deps) {
		d.Remuxer = mp4Remuxer{body: body}
		d.FreeBytes = func(string) (int64, error) { return 1 << 40, nil }
	})
	id := e.readyRecording(t, "Jeopardy!", "TV-G")
	if rr := doJSON(t, e.h, "PUT", fmt.Sprintf("/api/v1/recordings/%d/position", id), map[string]any{"positionSec": 312}, e.alice); rr.Code != http.StatusNoContent {
		t.Fatalf("position %d", rr.Code)
	}
	d := e.prepareUntilReady(t, id, e.alice)
	if d.SizeBytes != int64(len(body)) || d.FileName != "Jeopardy! - Pilot (2026-11-28).mp4" || d.DurationSec != 1800 || d.PositionSec != 312 ||
		!strings.HasPrefix(d.URL, fmt.Sprintf("/api/v1/recordings/%d/download/original.mp4?token=", id)) {
		t.Fatalf("ready: %+v", d)
	}

	get := func(path string, hdr map[string]string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", path, nil)
		for k, v := range hdr {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		e.h.ServeHTTP(rec, req)
		return rec
	}
	full := get(d.URL, nil)
	if full.Code != http.StatusOK || full.Body.String() != body || full.Header().Get("Content-Type") != "video/mp4" ||
		!strings.HasPrefix(full.Header().Get("Content-Disposition"), "attachment;") || full.Header().Get("Accept-Ranges") != "bytes" {
		t.Fatalf("full %d %v", full.Code, full.Header())
	}
	part := get(d.URL, map[string]string{"Range": "bytes=990-"})
	if part.Code != http.StatusPartialContent || part.Body.String() != body[990:] {
		t.Fatalf("range %d %q", part.Code, part.Body.String())
	}
	tok := d.URL[strings.Index(d.URL, "token=")+len("token="):]
	if c := get(fmt.Sprintf("/api/v1/recordings/%d/download/original.mp4?token=nope", id), nil).Code; c != http.StatusForbidden {
		t.Fatalf("bad token %d", c)
	}
	other := e.readyRecording(t, "Other", "TV-G")
	if c := get(fmt.Sprintf("/api/v1/recordings/%d/download/original.mp4?token=%s", other, tok), nil).Code; c != http.StatusForbidden {
		t.Fatalf("token for another recording %d", c)
	}
	if c := get(fmt.Sprintf("/api/v1/recordings/%d/download/index.m3u8?token=%s", id, tok), nil).Code; c != http.StatusNotFound {
		t.Fatalf("other file %d", c)
	}
	// Prepared for one recording only.
	if c := get(fmt.Sprintf("/api/v1/recordings/%d/download/original.mp4?token=%s", other, tok), nil).Code; c == http.StatusOK {
		t.Fatal("served an unprepared recording")
	}
	if rr := doJSON(t, e.h, "DELETE", fmt.Sprintf("/api/v1/recordings/%d", id), nil, e.alice); rr.Code != http.StatusNoContent {
		t.Fatalf("delete %d", rr.Code)
	}
	if c := get(d.URL, nil).Code; c != http.StatusNotFound {
		t.Fatalf("deleted recording %d", c)
	}
}

func TestPrepareDownloadNeedsPlayAccess(t *testing.T) {
	e := newDVREnvWith(t, func(d *dvr.Deps) {
		d.Remuxer = mp4Remuxer{body: "x"}
		d.FreeBytes = func(string) (int64, error) { return 1 << 40, nil }
	})
	mature := e.readyRecording(t, "Late", "TV-MA")
	if rr := doJSON(t, e.h, "PATCH", fmt.Sprintf("/api/v1/admin/users/%d", e.aliceID), map[string]any{"maxRating": "TV-PG"}, e.admin); rr.Code != http.StatusOK {
		t.Fatalf("set rating %d %s", rr.Code, rr.Body.String())
	}
	post := func(id int64, body any, hdr map[string]string) int {
		return doJSON(t, e.h, "POST", fmt.Sprintf("/api/v1/recordings/%d/download", id), body, hdr).Code
	}
	if c := post(mature, nil, e.alice); c != http.StatusForbidden {
		t.Fatalf("parental: %d", c)
	}
	if c := post(mature, nil, nil); c != http.StatusUnauthorized {
		t.Fatalf("anonymous: %d", c)
	}
	if c := post(mature, map[string]string{"quality": "huge"}, e.bob); c != http.StatusBadRequest {
		t.Fatalf("quality: %d", c)
	}
	if c := post(9999, nil, e.bob); c != http.StatusNotFound {
		t.Fatalf("missing: %d", c)
	}
	// No body means original quality.
	if c := post(mature, nil, e.bob); c != http.StatusOK {
		t.Fatalf("bob: %d", c)
	}
}

func TestPrepareDownloadOffWithoutRemuxer(t *testing.T) {
	e := newDVREnv(t)
	id := e.readyRecording(t, "Show", "")
	if rr := doJSON(t, e.h, "POST", fmt.Sprintf("/api/v1/recordings/%d/download", id), nil, e.alice); rr.Code != http.StatusServiceUnavailable {
		t.Fatalf("got %d %s", rr.Code, rr.Body.String())
	}
}
