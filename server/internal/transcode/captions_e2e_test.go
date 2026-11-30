//go:build ffmpeg

package transcode_test

import (
	"bytes"
	"context"
	"fmt"
	"math/bits"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ajthom90/bowtie/server/internal/transcode"
)

// TestInbandCaptionsSoftwareE2E is the caption round trip on libx264.
func TestInbandCaptionsSoftwareE2E(t *testing.T) {
	runInbandCaptionsE2E(t, transcode.Decision{VideoCodec: "h264", VideoEncoder: "libx264", Backend: transcode.BackendSoftware}, false)
}

// TestInbandCaptionsQSVE2E runs both QSV caption pipelines (software decode
// then vpp_qsv on FFmpeg 6.1+, or software filters) on an Intel iGPU.
// Skipped where h264_qsv can't encode.
func TestInbandCaptionsQSVE2E(t *testing.T) {
	ffmpeg := ffmpegBin()
	caps := transcode.Probe(context.Background(), ffmpeg)
	if !slices.Contains(caps.Available, transcode.BackendQSV) {
		t.Skip("no QSV encoder on this host")
	}
	d := transcode.Decision{VideoCodec: "h264", VideoEncoder: "h264_qsv", Backend: transcode.BackendQSV}
	t.Run("software filters", func(t *testing.T) { runInbandCaptionsE2E(t, d, false) })
	t.Run("vpp_qsv", func(t *testing.T) {
		if !transcode.VPPKeepsA53(caps.FFmpegVersion) {
			t.Skipf("vpp_qsv drops A/53 in FFmpeg %s", caps.FFmpegVersion)
		}
		runInbandCaptionsE2E(t, d, true)
	})
}

// runInbandCaptionsE2E feeds a broadcast-like MPEG-TS with CEA-608 captions
// (A/53 user data in the MPEG-2 video) through the live ladder on pipe:0 and
// decodes the captions back out of every rung's H.264 segments.
func runInbandCaptionsE2E(t *testing.T, d transcode.Decision, vppKeepsA53 bool) {
	t.Helper()
	ffmpeg := ffmpegBin()
	tmp := t.TempDir()
	input := captionedTS(t, ffmpeg, tmp, "HELLO", 12)
	outDir := filepath.Join(tmp, "out")
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(input)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	spec := transcode.JobSpec{
		Stdin:  f,
		OutDir: outDir,
		D:      d,
		Layout: transcode.Layout{
			Rungs: transcode.Ladder(480), AudioKbps: 96, VideoCodec: "h264",
			InbandCaptions: true, VPPKeepsA53: vppKeepsA53,
		},
	}
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	cmd := transcode.Command(ctx, ffmpeg, spec)
	if err := cmd.Run(); err != nil {
		t.Fatalf("ffmpeg %q: %v", cmd.Args, err)
	}
	for _, rung := range []string{"v480", "v360"} {
		segs, err := filepath.Glob(filepath.Join(outDir, rung+"_*.ts"))
		if err != nil || len(segs) < 3 {
			t.Fatalf("%s: segments %v (err %v)", rung, segs, err)
		}
		var got string
		for _, seg := range segs {
			got += decodeCaptions(t, ffmpeg, seg)
		}
		for i := 0; i < 5; i++ {
			if want := fmt.Sprintf("HELLO %d", i); !strings.Contains(got, want) {
				t.Fatalf("%s: caption %q missing from decoded captions:\n%s", rung, want, got)
			}
		}
	}
}

// decodeCaptions returns the CEA-608 text FFmpeg decodes from the video of
// one segment, as SRT.
func decodeCaptions(t *testing.T, ffmpeg, seg string) string {
	t.Helper()
	// lavfi movie= takes an escaped filename; the temp dir has no ':' or '\''.
	out, err := exec.Command(ffmpeg, "-hide_banner", "-loglevel", "error",
		"-f", "lavfi", "-i", "movie="+seg+"[out0+subcc]",
		"-map", "0:s", "-f", "srt", "-").Output()
	if err != nil {
		t.Fatalf("decode captions from %s: %v", seg, err)
	}
	return string(out)
}

// captionedTS writes an interlaced 29.97 MPEG-2 + AC-3 transport stream of
// secs seconds whose video carries pop-on CC1 captions "<text> 0",
// "<text> 1", … (one every 60 frames), the way ATSC broadcasts carry them:
// ATSC A/53 cc_data in picture user data.
func captionedTS(t *testing.T, ffmpeg, dir, text string, secs int) string {
	t.Helper()
	raw, es, ts := filepath.Join(dir, "raw.m2v"), filepath.Join(dir, "cc.m2v"), filepath.Join(dir, "cc.ts")
	run := func(args ...string) {
		t.Helper()
		if out, err := exec.Command(ffmpeg, append([]string{"-hide_banner", "-loglevel", "error", "-y"}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("ffmpeg %v: %v\n%s", args, err, out)
		}
	}
	run("-f", "lavfi", "-i", fmt.Sprintf("testsrc2=duration=%d:size=720x480:rate=30000/1001", secs),
		"-c:v", "mpeg2video", "-b:v", "2M", "-flags", "+ilme+ildct", "-f", "mpeg2video", raw)
	b, err := os.ReadFile(raw)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(es, injectCC1(b, text), 0o644); err != nil {
		t.Fatal(err)
	}
	run("-fflags", "+genpts", "-r", "30000/1001", "-f", "mpegvideo", "-i", es,
		"-f", "lavfi", "-i", fmt.Sprintf("sine=frequency=440:duration=%d", secs),
		"-map", "0:v", "-map", "1:a", "-c:v", "copy", "-c:a", "ac3", "-f", "mpegts", ts)
	return ts
}

// injectCC1 adds one CC1 byte pair per picture as A/53 user data (between
// the picture's headers and its first slice).
func injectCC1(es []byte, text string) []byte {
	odd := func(b byte) byte {
		b &= 0x7F
		if bits.OnesCount8(b)%2 == 0 {
			b |= 0x80
		}
		return b
	}
	caption := func(s string) [][2]byte {
		if len(s)%2 == 1 {
			s += " "
		}
		// RCL (resume caption loading), ENM (erase the off-screen memory).
		p := [][2]byte{{0x14, 0x20}, {0x14, 0x20}, {0x14, 0x2E}, {0x14, 0x2E}}
		for i := 0; i < len(s); i += 2 {
			p = append(p, [2]byte{s[i], s[i+1]})
		}
		return append(p, [2]byte{0x14, 0x2F}, [2]byte{0x14, 0x2F}) // EOC: show it
	}
	picture := []byte{0, 0, 1, 0x00}
	var out bytes.Buffer
	var queue [][2]byte
	last, n := 0, 0
	for i := bytes.Index(es, picture); i >= 0; n++ {
		if n%60 == 0 {
			queue = append(queue, caption(fmt.Sprintf("%s %d", text, n/60))...)
		}
		// First slice start code (00 00 01 01..AF) after the picture header.
		k := i + 4
		for {
			j := bytes.Index(es[k:], []byte{0, 0, 1})
			if j < 0 {
				k = len(es)
				break
			}
			k += j
			if c := es[k+3]; c >= 0x01 && c <= 0xAF {
				break
			}
			k += 3
		}
		pair := [2]byte{0x80, 0x80} // padding
		if len(queue) > 0 {
			pair, queue = queue[0], queue[1:]
		}
		out.Write(es[last:k])
		// user_data_start_code, "GA94", cc_data: process_cc_data_flag + cc_count 1,
		// em_data, one field-1 pair (marker 11111, cc_valid, cc_type 0), marker bits.
		out.Write([]byte{0, 0, 1, 0xB2, 'G', 'A', '9', '4', 0x03, 0x41, 0xFF, 0xFC, odd(pair[0]), odd(pair[1]), 0xFF})
		last = k
		next := bytes.Index(es[i+4:], picture)
		if next < 0 {
			break
		}
		i += 4 + next
	}
	out.Write(es[last:])
	return out.Bytes()
}
