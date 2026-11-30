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
//   - QSV: mpeg2_qsv never exports A/53, so there is nothing to keep
//   - VideoToolbox: off on purpose; its caption SEI breaks AVPlayer
//   - libx265: no A/53 support in the FFmpeg versions Bowtie ships
func KeepsA53(d Decision, ffmpegVersion string) bool {
	switch d.VideoEncoder {
	case "libx264", "h264_nvenc", "hevc_nvenc":
		return true
	case "h264_vaapi", "hevc_vaapi":
		major, ok := ffmpegMajor(ffmpegVersion)
		return ok && major >= 6
	default:
		return false
	}
}

// ffmpegMajor parses the major version from `ffmpeg -version`'s version
// field: "6.1.1-3ubuntu5" → 6, "n7.1" → 7. Git builds ("N-112345-g…") and
// unknown strings report false.
func ffmpegMajor(v string) (int, bool) {
	v = strings.TrimPrefix(strings.TrimSpace(v), "n")
	end := strings.IndexFunc(v, func(r rune) bool { return r < '0' || r > '9' })
	if end == 0 {
		return 0, false
	}
	if end > 0 {
		v = v[:end]
	}
	n, err := strconv.Atoi(v)
	return n, err == nil
}
