//go:build ffmpeg

package dvr

import (
	"bytes"
	"context"
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// A converted 35 s VOD gives a BIF with a 320x180 JPEG every 10 s.
func TestThumbnailsBIFE2E(t *testing.T) {
	ff, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not installed")
	}
	dir := t.TempDir()
	part := filepath.Join(dir, "part-001.ts")
	gen := exec.Command(ff, "-hide_banner", "-loglevel", "error",
		"-f", "lavfi", "-i", "testsrc2=size=640x480:rate=30000/1001",
		"-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000",
		"-t", "35", "-c:v", "mpeg2video", "-c:a", "ac3", "-f", "mpegts", part)
	if out, err := gen.CombinedOutput(); err != nil {
		t.Fatalf("generate part: %v\n%s", err, out)
	}
	hls := filepath.Join(dir, "hls")
	if _, err := (FFmpegConverter{FFmpegPath: ff, Decide: softwareDecision}).Convert(context.Background(), []string{part}, hls); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(hls, ThumbsName)
	if err := (FFmpegThumbnailer{FFmpegPath: ff}).Thumbnails(context.Background(), hls, out); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(b[:8], bifMagic) {
		t.Fatal("not a BIF file")
	}
	n := binary.LittleEndian.Uint32(b[12:])
	if n < 3 || n > 5 {
		t.Fatalf("%d thumbnails for 35 s, want about 4", n)
	}
	first := binary.LittleEndian.Uint32(b[68:])
	if !bytes.HasPrefix(b[first:], []byte{0xFF, 0xD8}) {
		t.Fatal("first image is not a JPEG")
	}
	// No work folder left beside the playlists.
	left, _ := filepath.Glob(filepath.Join(hls, "thumbs-*"))
	if len(left) != 0 {
		t.Fatalf("left behind %v", left)
	}
}
