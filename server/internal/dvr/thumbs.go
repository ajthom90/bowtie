package dvr

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"github.com/ajthom90/bowtie/server/internal/store"
)

// ThumbsName is a ready recording's trick-play thumbnails, a Roku BIF file
// beside its HLS playlists (served like them, with the same token).
const ThumbsName = "thumbs.bif"

// ThumbIntervalSec is the time between thumbnails.
const ThumbIntervalSec = 10

// Thumb size: 16:9 at Roku's HD BIF size (also used on FHD devices).
const thumbWidth, thumbHeight = 320, 180

// Thumbnailer writes a recording's trick-play thumbnails (a BIF file) from
// the VOD in hlsDir to out.
type Thumbnailer interface {
	Thumbnails(ctx context.Context, hlsDir, out string) error
}

// ThumbsPath is where a recording's BIF file lives.
func ThumbsPath(r store.Recording) string { return filepath.Join(PlaylistDir(r), ThumbsName) }

// HasThumbs reports whether a recording's BIF file is there.
func HasThumbs(r store.Recording) bool {
	if r.Dir == "" {
		return false
	}
	fi, err := os.Stat(ThumbsPath(r))
	return err == nil && fi.Size() > 0
}

// EnsureThumbnails queues thumbnail generation for a ready recording that
// has none yet. It never blocks; a recording that failed once isn't retried
// until the server restarts.
func (s *Service) EnsureThumbnails(id int64) {
	if s.deps.Thumbnailer == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopped || s.thumbQueued[id] || s.thumbFailed[id] || s.deleting[id] {
		return
	}
	s.thumbQueued[id] = true
	select {
	case s.thumbQueue <- id:
	default:
		delete(s.thumbQueued, id) // full: a later play asks again
	}
}

func (s *Service) thumbWorker() {
	defer s.wg.Done()
	for {
		select {
		case <-s.ctx.Done():
			return
		case id := <-s.thumbQueue:
			s.makeThumbs(id)
			s.mu.Lock()
			delete(s.thumbQueued, id)
			s.mu.Unlock()
		}
	}
}

func (s *Service) makeThumbs(id int64) {
	r, err := s.deps.Store.RecordingByID(id)
	if err != nil || r.State != store.RecReady || r.Dir == "" || HasThumbs(r) {
		return
	}
	ctx, cancel := context.WithCancel(s.ctx)
	defer cancel()
	s.mu.Lock()
	if s.deleting[id] {
		s.mu.Unlock()
		return
	}
	s.thumbing[id] = cancel
	s.mu.Unlock()
	out := ThumbsPath(r)
	tmp := out + ".tmp"
	err = s.deps.Thumbnailer.Thumbnails(ctx, PlaylistDir(r), tmp)
	if err == nil {
		err = os.Rename(tmp, out)
	}
	s.mu.Lock()
	delete(s.thumbing, id)
	if err != nil && ctx.Err() == nil {
		s.thumbFailed[id] = true
	}
	s.mu.Unlock()
	if err != nil {
		_ = os.Remove(tmp)
		if ctx.Err() == nil {
			log.Printf("dvr: thumbnails for recording %d: %v", id, err)
		}
	}
}

// FFmpegThumbnailer grabs one frame every ThumbIntervalSec from the VOD's
// video playlist (keyframes only, so it reads fast) and packs them as BIF.
type FFmpegThumbnailer struct {
	FFmpegPath string
}

func (t FFmpegThumbnailer) Thumbnails(ctx context.Context, hlsDir, out string) error {
	work, err := os.MkdirTemp(filepath.Dir(out), "thumbs-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(work) }()
	args := []string{"-hide_banner", "-loglevel", "error", "-nostats", "-y",
		"-skip_frame", "nokey", "-i", vodVideoPlaylist(hlsDir),
		"-map", "0:v:0", "-an", "-sn",
		"-vf", fmt.Sprintf("fps=1/%d,scale=%d:%d:force_original_aspect_ratio=decrease,pad=%d:%d:(ow-iw)/2:(oh-ih)/2",
			ThumbIntervalSec, thumbWidth, thumbHeight, thumbWidth, thumbHeight),
		"-q:v", "5", filepath.Join(work, "%06d.jpg")}
	cmd := exec.CommandContext(ctx, t.FFmpegPath, args...)
	var stderr strings.Builder
	cmd.Stderr = &limitedWriter{w: &stderr, n: 4096}
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("ffmpeg: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	names, err := filepath.Glob(filepath.Join(work, "*.jpg"))
	if err != nil {
		return err
	}
	if len(names) == 0 {
		return errors.New("ffmpeg wrote no frames")
	}
	sort.Strings(names)
	frames := make([][]byte, 0, len(names))
	for _, n := range names {
		b, err := os.ReadFile(n)
		if err != nil {
			return err
		}
		frames = append(frames, b)
	}
	f, err := os.Create(out)
	if err != nil {
		return err
	}
	if err := WriteBIF(f, frames, ThumbIntervalSec); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

// bifMagic starts every BIF file.
var bifMagic = []byte{0x89, 'B', 'I', 'F', '\r', '\n', 0x1a, '\n'}

// bifHeaderSize: magic, version, image count, timestamp multiplier, then
// reserved zeros up to the index.
const bifHeaderSize = 64

// WriteBIF writes JPEG frames, one every intervalSec starting at 0, as a Roku
// BIF file: a 64-byte header, an index of (timestamp, offset) pairs closed by
// (0xFFFFFFFF, end offset), then the images. All numbers little-endian; a
// timestamp times the header's multiplier (1000) is milliseconds.
func WriteBIF(w io.Writer, frames [][]byte, intervalSec int) error {
	if intervalSec <= 0 {
		return errors.New("bif: interval must be positive")
	}
	var buf bytes.Buffer
	buf.Write(bifMagic)
	le := binary.LittleEndian
	put := func(v uint32) {
		var b [4]byte
		le.PutUint32(b[:], v)
		buf.Write(b[:])
	}
	put(0)                   // version
	put(uint32(len(frames))) // images
	put(1000)                // timestamp multiplier: timestamps are seconds
	buf.Write(make([]byte, bifHeaderSize-buf.Len()))
	offset := uint32(bifHeaderSize + 8*(len(frames)+1))
	for i, fr := range frames {
		put(uint32(i * intervalSec))
		put(offset)
		offset += uint32(len(fr))
	}
	put(0xFFFFFFFF)
	put(offset)
	if _, err := w.Write(buf.Bytes()); err != nil {
		return err
	}
	for _, fr := range frames {
		if _, err := w.Write(fr); err != nil {
			return err
		}
	}
	return nil
}
