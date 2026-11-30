package transcode

import "testing"

func TestKeepsA53(t *testing.T) {
	cases := []struct {
		encoder, version string
		want             bool
	}{
		{"libx264", "5.1.6-0+deb12u1", true},
		{"libx264", "", true},
		{"h264_nvenc", "5.1.6-0+deb12u1", true},
		{"hevc_nvenc", "5.1.6-0+deb12u1", true},
		{"h264_vaapi", "5.1.6-0+deb12u1", false}, // no a53_cc SEI before 6.0
		{"h264_vaapi", "6.1.1-3ubuntu5", true},
		{"hevc_vaapi", "n7.1", true},
		{"h264_vaapi", "N-112345-gdeadbeef", false}, // git build: unknown
		{"h264_vaapi", "", false},
		{"h264_qsv", "5.1.6-0+deb12u1", true}, // decoded in software
		{"h264_qsv", "", true},
		{"hevc_qsv", "7.1.1-1+b1", false},
		{"h264_videotoolbox", "8.0.1", false},
		{"hevc_videotoolbox", "8.0.1", false},
		{"libx265", "7.1", false},
	}
	for _, c := range cases {
		if got := KeepsA53(Decision{VideoEncoder: c.encoder}, c.version); got != c.want {
			t.Errorf("KeepsA53(%s, %q)=%v want %v", c.encoder, c.version, got, c.want)
		}
	}
}

func TestVPPKeepsA53(t *testing.T) {
	cases := map[string]bool{
		"5.1.6-0+deb12u1": false, "6.0": false, "n6.0.1": false,
		"6.1.1-3ubuntu5": true, "n7.1": true, "7.1.1-1+b1": true, "8": true,
		"": false, "N-112345-gdeadbeef": false,
	}
	for v, want := range cases {
		if got := VPPKeepsA53(v); got != want {
			t.Errorf("VPPKeepsA53(%q)=%v want %v", v, got, want)
		}
	}
}

func TestFFmpegRelease(t *testing.T) {
	cases := map[string][2]int{"5.1.6-0+deb12u1": {5, 1}, "6.1.1-3ubuntu5": {6, 1}, "n7.1": {7, 1}, "8.0.1": {8, 0}, "10.0": {10, 0}, "8": {8, 0}}
	for v, want := range cases {
		if major, minor, ok := ffmpegRelease(v); !ok || major != want[0] || minor != want[1] {
			t.Errorf("ffmpegRelease(%q)=%d.%d,%v want %d.%d", v, major, minor, ok, want[0], want[1])
		}
	}
	for _, v := range []string{"", "N-112345-g1", "git-2024"} {
		if _, _, ok := ffmpegRelease(v); ok {
			t.Errorf("ffmpegRelease(%q) should be unknown", v)
		}
	}
}
