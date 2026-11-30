package stream

import (
	"context"
	"testing"

	"github.com/ajthom90/bowtie/server/internal/transcode"
)

// inbandManager is newProbeManager on a software encoder with the WebVTT
// tap off, as production runs.
func inbandManager(t *testing.T, multitrack bool) (*Manager, *IngestManager, *stubRunner, int64) {
	t.Helper()
	m, im, runner, chID := newProbeManager(t, false, multitrack)
	m.caps = softwareCaps()
	m.liveCaptions = false
	return m, im, runner, chID
}

func TestInbandCaptionsOnByDefault(t *testing.T) {
	m, im, runner, chID := inbandManager(t, true)
	h, err := m.Start(context.Background(), viewer("a", ""), chID, clientCaps(""))
	if err != nil {
		t.Fatal(err)
	}
	spec := runner.LastSpec()
	if !spec.Layout.InbandCaptions || spec.Layout.Captions || spec.CaptionInput != nil {
		t.Fatalf("want in-band captions only: layout=%+v captionInput=%v", spec.Layout, spec.CaptionInput != nil)
	}
	if n := im.attachCalls.Load(); n != 1 {
		t.Fatalf("attach calls=%d want 1 (no caption tap)", n)
	}
	media, ok := m.SessionMediaOf(h.ViewerID)
	if !ok || !media.Layout.InbandCaptions {
		t.Fatalf("session media layout=%+v ok=%v", media.Layout, ok)
	}
}

func TestInbandCaptionsOffWithKillSwitch(t *testing.T) {
	m, _, runner, chID := inbandManager(t, false)
	if _, err := m.Start(context.Background(), viewer("a", ""), chID, clientCaps("")); err != nil {
		t.Fatal(err)
	}
	if l := runner.LastSpec().Layout; l.InbandCaptions || l.Captions {
		t.Fatalf("BOWTIE_MULTITRACK=off must drop captions: %+v", l)
	}
}

func TestInbandCaptionsOffWhenEncoderDropsThem(t *testing.T) {
	m, _, runner, chID := inbandManager(t, true)
	m.caps = vtCaps() // VideoToolbox: -a53cc 0 on purpose
	if _, err := m.Start(context.Background(), viewer("a", ""), chID, clientCaps("")); err != nil {
		t.Fatal(err)
	}
	if l := runner.LastSpec().Layout; l.InbandCaptions {
		t.Fatalf("VideoToolbox drops A/53; master must not declare CC1: %+v", l)
	}
}

func TestLiveCaptionsReplaceInband(t *testing.T) {
	m, _, runner, chID := inbandManager(t, true)
	m.liveCaptions = true
	if _, err := m.Start(context.Background(), viewer("a", ""), chID, clientCaps("")); err != nil {
		t.Fatal(err)
	}
	if l := runner.LastSpec().Layout; !l.Captions || l.InbandCaptions {
		t.Fatalf("WebVTT tap set: in-band must be off (captions would show twice): %+v", l)
	}
}

func TestFallbackKeepsInbandCaptions(t *testing.T) {
	m, _, runner, chID := inbandManager(t, true)
	runner.onStart = func(spec transcode.JobSpec) {
		if !spec.Layout.IsSafe() {
			runner.failNext = true
		}
	}
	if _, err := m.Start(context.Background(), viewer("a", ""), chID, clientCaps("")); err != nil {
		t.Fatalf("Start: %v", err)
	}
	specs := runner.Specs()
	if len(specs) != 2 || specs[0].Layout.IsSafe() || !specs[1].Layout.IsSafe() {
		t.Fatalf("want full then fallback layout, got %d specs", len(specs))
	}
	if !specs[1].Layout.InbandCaptions {
		t.Fatalf("fallback dropped in-band captions: %+v", specs[1].Layout)
	}
}

func qsvCaps(version string) transcode.Capabilities {
	return transcode.Capabilities{
		Available:     []transcode.Backend{transcode.BackendQSV},
		HEVC:          map[transcode.Backend]bool{},
		FFmpegVersion: version,
	}
}

func TestInbandCaptionsOnQSV(t *testing.T) {
	for version, vpp := range map[string]bool{"5.1.6-0+deb12u1": false, "7.1.1-1+b1": true} {
		m, _, runner, chID := inbandManager(t, true)
		m.caps = qsvCaps(version)
		if _, err := m.Start(context.Background(), viewer("a", ""), chID, clientCaps("")); err != nil {
			t.Fatal(err)
		}
		spec := runner.LastSpec()
		if spec.D.VideoEncoder != "h264_qsv" || !spec.Layout.InbandCaptions || spec.Layout.VPPKeepsA53 != vpp {
			t.Fatalf("FFmpeg %s: want h264_qsv with in-band captions, VPPKeepsA53=%v: %s %+v", version, vpp, spec.D.VideoEncoder, spec.Layout)
		}
	}
}

func TestQSVFallbackDropsInbandCaptions(t *testing.T) {
	m, _, runner, chID := inbandManager(t, true)
	m.caps = qsvCaps("7.1.1-1+b1")
	runner.onStart = func(spec transcode.JobSpec) {
		if !spec.Layout.IsSafe() {
			runner.failNext = true
		}
	}
	if _, err := m.Start(context.Background(), viewer("a", ""), chID, clientCaps("")); err != nil {
		t.Fatalf("Start: %v", err)
	}
	specs := runner.Specs()
	if len(specs) != 2 || !specs[0].Layout.InbandCaptions || specs[1].Layout.InbandCaptions {
		t.Fatalf("want captions, then the all-hardware fallback without them; got %d specs", len(specs))
	}
}
