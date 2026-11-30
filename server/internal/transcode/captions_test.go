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
		{"h264_qsv", "7.1.1-1+b1", false}, // mpeg2_qsv drops A/53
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

func TestFFmpegMajor(t *testing.T) {
	cases := map[string]int{"5.1.6-0+deb12u1": 5, "6.1.1-3ubuntu5": 6, "n7.1": 7, "8.0.1": 8, "10.0": 10}
	for v, want := range cases {
		if got, ok := ffmpegMajor(v); !ok || got != want {
			t.Errorf("ffmpegMajor(%q)=%d,%v want %d", v, got, ok, want)
		}
	}
	for _, v := range []string{"", "N-112345-g1", "git-2024"} {
		if _, ok := ffmpegMajor(v); ok {
			t.Errorf("ffmpegMajor(%q) should be unknown", v)
		}
	}
}
