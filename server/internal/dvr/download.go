package dvr

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/ajthom90/bowtie/server/internal/store"
)

// Offline downloads: a ready recording's HLS VOD remuxed (no re-encode) into
// one MP4 a phone or browser can save and play without the server. The MP4 is
// a cache in <recording>/download/, prepared on request and removed when
// nobody has fetched it for DownloadKeep.

// DownloadOriginal is the only download quality so far: the recording's own
// video and first AAC track.
const DownloadOriginal = "original"

const (
	downloadDir = "download"
	// DownloadKeep: a prepared copy nobody fetched for this long is deleted.
	DownloadKeep = 72 * time.Hour
)

// Download states.
const (
	DownloadPreparing = "preparing"
	DownloadReady     = "ready"
	DownloadFailed    = "failed"
)

var (
	// ErrDownloadsOff: the server has no remuxer (no FFmpeg).
	ErrDownloadsOff = errors.New("downloads aren't available on this server")
	// ErrBadQuality: a quality other than DownloadOriginal.
	ErrBadQuality = errors.New("unknown download quality")
	// ErrNoSpace: not enough free disk for the copy.
	ErrNoSpace = errors.New("the server doesn't have enough free space to prepare this download")
)

// Remuxer writes one MP4 from a recording's HLS VOD.
type Remuxer interface {
	// Remux reads the VOD in hlsDir and writes out. dur is the recording's
	// length, for progress (0..1) reports.
	Remux(ctx context.Context, hlsDir, out string, dur time.Duration, progress func(float64)) error
}

// DownloadStatus is where a recording's download stands.
type DownloadStatus struct {
	State     string
	Progress  float64 // 0..1 while preparing
	SizeBytes int64   // ready
	Error     string  // failed
}

type downloadJob struct {
	progress float64
	err      error
	done     bool
	cancel   context.CancelFunc
}

// DownloadFileName is the MP4's name for a quality.
func DownloadFileName(quality string) string { return quality + ".mp4" }

func downloadPath(r store.Recording, quality string) string {
	return filepath.Join(r.Dir, downloadDir, DownloadFileName(quality))
}

func usedMarker(path string) string { return strings.TrimSuffix(path, ".mp4") + ".used" }

// PrepareDownload starts (or reports on) the MP4 for a ready recording.
// Call it again to follow progress. After a failure it reports the failure
// once; the next call tries again.
func (s *Service) PrepareDownload(r store.Recording, quality string) (DownloadStatus, error) {
	if s.deps.Remuxer == nil {
		return DownloadStatus{}, ErrDownloadsOff
	}
	if quality != DownloadOriginal {
		return DownloadStatus{}, ErrBadQuality
	}
	if r.State != store.RecReady || r.Dir == "" {
		return DownloadStatus{}, ErrNotReady
	}
	path := downloadPath(r, quality)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopped || s.deleting[r.ID] {
		return DownloadStatus{}, ErrNotReady
	}
	if j := s.downloads[r.ID]; j != nil {
		switch {
		case !j.done:
			return DownloadStatus{State: DownloadPreparing, Progress: j.progress}, nil
		case j.err != nil:
			delete(s.downloads, r.ID)
			return DownloadStatus{State: DownloadFailed, Error: j.err.Error()}, nil
		}
		delete(s.downloads, r.ID) // done: the file below says ready
	}
	if fi, err := os.Stat(path); err == nil {
		return DownloadStatus{State: DownloadReady, SizeBytes: fi.Size()}, nil
	}
	free, err := s.deps.FreeBytes(s.deps.Dir)
	if err == nil && free < r.SizeBytes+diskFloor {
		return DownloadStatus{}, ErrNoSpace
	}
	ctx, cancel := context.WithCancel(s.ctx)
	j := &downloadJob{cancel: cancel}
	s.downloads[r.ID] = j
	s.wg.Add(1)
	go s.runDownload(ctx, j, r, path)
	return DownloadStatus{State: DownloadPreparing}, nil
}

func (s *Service) runDownload(ctx context.Context, j *downloadJob, r store.Recording, path string) {
	defer s.wg.Done()
	defer j.cancel()
	err := func() error {
		select { // one remux at a time: they are disk-bound
		case s.downloadSem <- struct{}{}:
			defer func() { <-s.downloadSem }()
		case <-ctx.Done():
			return ctx.Err()
		}
		if ctx.Err() != nil {
			return ctx.Err() // deleted while waiting its turn
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		tmp := path + ".tmp"
		dur := time.Duration(r.DurationSec) * time.Second
		err := s.deps.Remuxer.Remux(ctx, PlaylistDir(r), tmp, dur, func(p float64) {
			s.mu.Lock()
			j.progress = p
			s.mu.Unlock()
		})
		if err == nil {
			err = os.Rename(tmp, path)
		}
		if err != nil {
			_ = os.Remove(tmp)
			return err
		}
		_ = touch(usedMarker(path)) // a fresh copy gets the full DownloadKeep
		return nil
	}()
	s.mu.Lock()
	defer s.mu.Unlock()
	j.done, j.err, j.progress = true, err, 1
	if err != nil {
		if ctx.Err() != nil {
			delete(s.downloads, r.ID) // deleted or shutting down: nothing to report
			return
		}
		log.Printf("dvr: prepare download of recording %d: %v", r.ID, err)
		j.err = errors.New("Preparing the download failed. Try again.") //nolint:staticcheck // shown to the viewer as written
	}
}

// DownloadFile is the prepared MP4's path for a ready recording, and notes
// that it was fetched (so it is kept another DownloadKeep).
func (s *Service) DownloadFile(r store.Recording, quality string) (string, error) {
	if quality != DownloadOriginal {
		return "", ErrBadQuality
	}
	if r.State != store.RecReady || r.Dir == "" {
		return "", ErrNotReady
	}
	path := downloadPath(r, quality)
	if _, err := os.Stat(path); err != nil {
		return "", os.ErrNotExist
	}
	_ = touch(usedMarker(path))
	return path, nil
}

// cancelDownload stops a recording's remux (its folder is going away).
// Caller holds s.mu.
func (s *Service) cancelDownload(id int64) {
	if j := s.downloads[id]; j != nil {
		j.cancel()
	}
}

// pruneDownloads deletes prepared copies. With all set it drops every copy
// that isn't being written (disk is low); otherwise only those nobody fetched
// for DownloadKeep.
func (s *Service) pruneDownloads(all bool) {
	rows, err := s.deps.Store.ListRecordings(store.RecReady)
	if err != nil {
		return
	}
	now := s.deps.Clock()
	for _, r := range rows {
		if r.Dir == "" {
			continue
		}
		dir := filepath.Join(r.Dir, downloadDir)
		if _, err := os.Stat(dir); err != nil {
			continue
		}
		s.mu.Lock()
		busy := s.downloads[r.ID] != nil && !s.downloads[r.ID].done
		s.mu.Unlock()
		if busy {
			continue
		}
		if !all {
			path := downloadPath(r, DownloadOriginal)
			last, err := os.Stat(usedMarker(path))
			if err != nil {
				last, err = os.Stat(path)
			}
			if err == nil && now.Sub(last.ModTime()) < DownloadKeep {
				continue
			}
		}
		if err := os.RemoveAll(dir); err != nil {
			log.Printf("dvr: remove download copy %s: %v", dir, err)
		}
	}
}

func touch(path string) error {
	now := time.Now()
	if err := os.Chtimes(path, now, now); err == nil {
		return nil
	}
	return os.WriteFile(path, nil, 0o644)
}

// FFmpegRemuxer remuxes with FFmpeg: the VOD's video playlist and its first
// AAC playlist, stream-copied into a fast-start MP4.
type FFmpegRemuxer struct {
	FFmpegPath string
}

// Remux implements Remuxer.
func (m FFmpegRemuxer) Remux(ctx context.Context, hlsDir, out string, dur time.Duration, progress func(float64)) error {
	video := vodVideoPlaylist(hlsDir)
	audio := filepath.Join(hlsDir, "aac0.m3u8")
	args := []string{"-hide_banner", "-loglevel", "error", "-nostats", "-y",
		"-i", video}
	maps := []string{"-map", "0:v:0"}
	if _, err := os.Stat(audio); err == nil {
		args = append(args, "-i", audio)
		maps = append(maps, "-map", "1:a:0")
	}
	args = append(args, maps...)
	args = append(args, "-c", "copy", "-movflags", "+faststart",
		"-progress", "pipe:1", "-f", "mp4", out)
	cmd := exec.CommandContext(ctx, m.FFmpegPath, args...)
	var stderr strings.Builder
	cmd.Stderr = &limitedWriter{w: &stderr, n: 4096}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	readProgress(stdout, dur, progress)
	if err := cmd.Wait(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("ffmpeg: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return nil
}

// readProgress reports FFmpeg's -progress out_time_us against dur until r
// ends.
func readProgress(r io.Reader, dur time.Duration, progress func(float64)) {
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		v, ok := strings.CutPrefix(sc.Text(), "out_time_us=")
		if !ok || dur <= 0 || progress == nil {
			continue
		}
		us, err := strconv.ParseInt(v, 10, 64)
		if err != nil || us < 0 {
			continue
		}
		p := float64(us) / float64(dur.Microseconds())
		if p > 0.99 {
			p = 0.99 // 1 means done; the faststart pass still has to run
		}
		progress(p)
	}
	_, _ = io.Copy(io.Discard, r)
}

type limitedWriter struct {
	w io.Writer
	n int
}

func (l *limitedWriter) Write(p []byte) (int, error) {
	if l.n > 0 {
		q := p
		if len(q) > l.n {
			q = q[:l.n]
		}
		_, _ = l.w.Write(q)
		l.n -= len(q)
	}
	return len(p), nil
}
