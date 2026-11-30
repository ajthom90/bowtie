package transcode

import (
	"strconv"
	"strings"
)

// KeepsA53 reports whether d's pipeline carries the broadcast's CEA-608
// captions (A/53 data on each decoded frame) through to the encoded video,
// so the master can declare them in-band. ffmpegVersion is
// Capabilities.FFmpegVersion ("5.1.6-0+deb12u1", "n7.1", …).
//
// Every decoder Bowtie uses exports A/53 except the QSV ones, and every
// deinterlace/scale filter copies it to its output except vpp_qsv before
// FFmpeg 6.1. Encoders:
//   - libx264, h264_nvenc, hevc_nvenc: -a53cc (FFmpeg 5.1 and later)
//   - h264_vaapi, hevc_vaapi: -sei a53_cc, on by default from FFmpeg 6.0
//   - h264_qsv: -a53cc, but mpeg2_qsv never exports A/53, so a session with
//     in-band captions decodes in software (see Layout.VPPKeepsA53)
//   - hevc_qsv: no A/53 support in any FFmpeg version
//   - VideoToolbox: off on purpose; its caption SEI breaks AVPlayer
//   - libx265: no A/53 support in the FFmpeg versions Bowtie ships
func KeepsA53(d Decision, ffmpegVersion string) bool {
	switch d.VideoEncoder {
	case "libx264", "h264_nvenc", "hevc_nvenc", "h264_qsv":
		return true
	case "h264_vaapi", "hevc_vaapi":
		major, _, ok := ffmpegRelease(ffmpegVersion)
		return ok && major >= 6
	default:
		return false
	}
}

// VPPKeepsA53 reports whether vpp_qsv copies A/53 data to its output
// frames, which it does from FFmpeg 6.1. Unknown versions report false.
func VPPKeepsA53(ffmpegVersion string) bool {
	major, minor, ok := ffmpegRelease(ffmpegVersion)
	return ok && (major > 6 || major == 6 && minor >= 1)
}

// ffmpegRelease parses the major and minor version from `ffmpeg -version`'s
// version field: "6.1.1-3ubuntu5" → 6, 1; "n7.1" → 7, 1; "8" → 8, 0. Git
// builds ("N-112345-g…") and unknown strings report false.
func ffmpegRelease(v string) (major, minor int, ok bool) {
	v = strings.TrimPrefix(strings.TrimSpace(v), "n")
	major, rest, ok := leadingInt(v)
	if !ok {
		return 0, 0, false
	}
	if strings.HasPrefix(rest, ".") {
		minor, _, _ = leadingInt(rest[1:])
	}
	return major, minor, true
}

// leadingInt parses the digits at the start of s and returns what follows.
func leadingInt(s string) (int, string, bool) {
	end := strings.IndexFunc(s, func(r rune) bool { return r < '0' || r > '9' })
	if end < 0 {
		end = len(s)
	}
	if end == 0 {
		return 0, s, false
	}
	n, err := strconv.Atoi(s[:end])
	return n, s[end:], err == nil
}
