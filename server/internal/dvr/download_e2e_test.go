//go:build ffmpeg

package dvr

import (
	"context"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// A converted VOD remuxes into one MP4 with its video and AAC audio and the
// same length, reporting progress on the way.
func TestRemuxVODToMP4E2E(t *testing.T) {
	ff, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not installed")
	}
	probe, err := exec.LookPath("ffprobe")
	if err != nil {
		t.Skip("ffprobe not installed")
	}
	dir := t.TempDir()
	part := filepath.Join(dir, "part-001.ts")
	gen := exec.Command(ff, "-hide_banner", "-loglevel", "error",
		"-f", "lavfi", "-i", "testsrc2=size=640x480:rate=30000/1001",
		"-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000",
		"-t", "8", "-c:v", "mpeg2video", "-c:a", "ac3", "-f", "mpegts", part)
	if out, err := gen.CombinedOutput(); err != nil {
		t.Fatalf("generate part: %v\n%s", err, out)
	}
	hls := filepath.Join(dir, "hls")
	dur, err := FFmpegConverter{FFmpegPath: ff, Decide: softwareDecision}.Convert(context.Background(), []string{part}, hls)
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "original.mp4")
	var last float64
	if err := (FFmpegRemuxer{FFmpegPath: ff}).Remux(context.Background(), hls, out, dur, func(p float64) { last = p }); err != nil {
		t.Fatal(err)
	}
	if last <= 0 || last >= 1 {
		t.Fatalf("last progress %v", last)
	}
	info, err := exec.Command(probe, "-v", "error", "-show_entries", "stream=codec_name:format=duration,format_name",
		"-of", "default=nw=1:nk=1", out).Output()
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Fields(string(info))
	got := strings.Join(lines, " ")
	if !strings.Contains(got, "h264") || !strings.Contains(got, "aac") || !strings.Contains(got, "mp4") {
		t.Fatalf("probe: %s", got)
	}
	sec, _ := strconv.ParseFloat(lines[len(lines)-1], 64)
	if sec < dur.Seconds()-1 || sec > dur.Seconds()+1 {
		t.Fatalf("mp4 %vs, VOD %v", sec, dur)
	}
}
