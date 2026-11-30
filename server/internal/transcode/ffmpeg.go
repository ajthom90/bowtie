package transcode

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

// JobSpec describes a single FFmpeg HLS transcode job.
type JobSpec struct {
	InputURL string
	OutDir   string
	D        Decision
	// HLSListSize is the -hls_list_size value (DVR window in segments).
	// Zero means the historical default of 30 (~2 min at 4s segments).
	HLSListSize int
	// Stdin, when non-nil, feeds MPEG-TS via pipe:0 instead of InputURL.
	// BuildArgs emits the hardened live input (liveInputArgs) and -i pipe:0;
	// Command wires cmd.Stdin.
	// Used by the per-channel ingest fan-out so FFmpeg does not dial the device.
	Stdin io.Reader
	// Append marks a restart into an existing session dir: FFmpeg continues the
	// playlist's numbering and marks a discontinuity instead of starting over at
	// seg00000 (which freezes players). Verified on FFmpeg 5.1.9 and 8.0.1.
	Append bool
	// Layout is the session's HLS output (rungs, audio renditions, captions).
	// The zero Layout is one rung from D.Profile plus one AAC track.
	Layout Layout
	// CaptionInput is fed to FFmpeg on fd 3 by the runner when Layout.Captions
	// is set: a second ingest subscriber of the same channel.
	CaptionInput io.Reader
	// VOD converts a finished DVR recording: InputURL is an FFmpeg concat
	// list of its capture parts (the concat demuxer offsets each part's
	// timestamps, so a restarted stream joins cleanly). Every segment is kept,
	// segments are 6 s, and the playlist gets an end marker.
	VOD bool
}

// DefaultHLSListSize is used when JobSpec.HLSListSize is 0 (legacy / unset).
const DefaultHLSListSize = 30

// liveAudioFilter keeps live audio (AAC and the re-encoded AC-3) sample-continuous:
// it pads holes (discarded packets, re-based timestamps) with silence and trims
// overlaps, so audio stays on the video's timestamps.
const liveAudioFilter = "aresample=async=1:min_hard_comp=0.02:first_pts=0"

// liveVideoClamp and liveAudioClamp take timestamp steps out of the live
// input: a corrupt PES timestamp, an ad splice, a dropout. FFmpeg would
// otherwise fill a forward step with duplicated frames (one bad PTS of +9 s
// froze the picture for 9 s and grew the timeline by as much) and keep a
// dropout as a replayed frozen picture. A frame whose timestamp moves
// backwards or more than 0.5 s forwards from the one before is placed one
// frame duration after the previous output frame instead, and every later
// frame keeps that new offset, so:
//   - a single bad timestamp (a spike out and back) costs nothing: both edges
//     are steps, and the offset returns to where it was;
//   - a splice or dropout is closed, in every stream alike, because each
//     stream sees the same step: no lip-sync drift;
//   - gaps under 0.5 s (packets lost to noise) are kept as they are.
//
// Every live output gets the clamp at the same point: the video graph, the
// caption decoder's graph (cue times follow the video), AAC and the AC-3
// re-encode. The expression keeps its state in st()/ld() variables, which
// persist between frames: 0 is the offset, 1 the last normal frame step.
// Chosen over -dts_delta_threshold, which re-bases ad splices and never
// reaches the caption input, and over a stateless clip of each step, which
// shifted the video against the audio by up to 0.5 s per bad timestamp
// (stream resilience plan, Task 6). setpts only rewrites timestamps, so it
// runs on hardware frames too. Works on FFmpeg 5.1 and later.
var (
	liveVideoClamp = tsClamp("setpts")
	liveAudioClamp = tsClamp("asetpts")
)

// tsClamp is the clamp expression for filter f (setpts or asetpts), escaped
// for a filtergraph.
func tsClamp(f string) string {
	const maxStep = "0.5"
	d := "PTS-PREV_INPTS"
	expr := "if(eq(N,0),PTS," +
		"if(gt(" + d + ",0)*lte(" + d + "," + maxStep + "/TB)," +
		"st(1," + d + ");PTS+ld(0)," +
		"st(0,PREV_OUTPTS+max(ld(1),1)-PTS);PTS+ld(0)))"
	expr = strings.NewReplacer(",", "\\,", ";", "\\;").Replace(expr)
	return f + "='" + expr + "'"
}

// liveInputArgs harden the live pipe (dirty ATSC transport streams): genpts
// fills missing timestamps, ignore_err keeps decoding past damaged frames,
// the larger probe still finds every PMT stream when the first seconds are
// damaged, and the thread queue absorbs the burst after a stall.
// Deliberate deviation from spec §1.1: analyzeduration stays at FFmpeg's default
// because the live pipe waits it out in full, so 10M doubled start latency.
func liveInputArgs() []string {
	return []string{
		"-thread_queue_size", "1024", "-probesize", "20M",
		"-fflags", "+discardcorrupt+genpts", "-err_detect", "ignore_err",
	}
}

// BuildArgs returns the full FFmpeg argv for s (excluding the binary path).
// Argument order is part of the contract; see plan Task 13.
func BuildArgs(s JobSpec) []string {
	// omit_endlist: FFmpeg exits gracefully when Bowtie closes its input (a
	// restart Bowtie triggers); its trailer must not tell players the stream
	// is over, because the restarted process continues the same playlist.
	// program_date_time: SharePlay syncs live HLS by EXT-X-PROGRAM-DATE-TIME,
	// and every participant reads the same playlist (one clock).
	hlsFlags := "delete_segments+temp_file+omit_endlist+program_date_time"
	if s.VOD {
		hlsFlags = "temp_file"
	}
	if s.Append {
		hlsFlags += "+append_list+discont_start"
	}
	args := []string{"-hide_banner", "-loglevel", "warning", "-nostats"}

	l := s.Layout
	// QSV with in-band captions: mpeg2_qsv drops the A/53 data, so decode
	// in software. vpp_qsv keeps A/53 from FFmpeg 6.1 (upload for it);
	// before that, deinterlace and scale in software too. h264_qsv takes
	// system-memory NV12, so only the upload needs a filter device.
	graph := graphSpec{backend: s.D.Backend}
	switch {
	case s.D.Backend == BackendQSV && l.closedCaptions() && l.VPPKeepsA53:
		args = append(args, "-init_hw_device", "qsv=hw", "-filter_hw_device", "hw")
		graph.pre = "format=nv12,hwupload=extra_hw_frames=64,"
	case s.D.Backend == BackendQSV && l.closedCaptions():
		graph = graphSpec{backend: BackendSoftware, post: ",format=nv12"}
	default:
		args = append(args, inputHWAccel(s.D.Backend)...)
	}
	if s.Stdin != nil {
		// Pipe input from ingest fan-out.
		args = append(args, liveInputArgs()...)
		args = append(args, "-i", "pipe:0")
	} else if s.VOD {
		// Capture parts can start mid-GOP and carry gaps; regenerate PTS.
		args = append(args, "-fflags", "+discardcorrupt+genpts", "-f", "concat", "-safe", "0", "-i", s.InputURL)
	} else {
		args = append(args, "-i", s.InputURL)
	}

	if l.Captions {
		// Same TS again on fd 3, decoded in software only for CEA-608.
		// Field 1 carries CC1; "auto" can lock onto field 2 (XDS/program info).
		// Live-only: fd 3 exists only with Stdin; VOD layouts never set Captions.
		// The same clamp as the video, so cue times follow it.
		cc := "movie='pipe\\:3':format_opts='probesize=20M'"
		if s.Stdin != nil {
			cc += "," + liveVideoClamp
		}
		args = append(args, "-thread_queue_size", "1024", "-data_field", "first", "-f", "lavfi", "-i",
			cc+"[out0+subcc]")
	}
	rungs := l.Rungs
	if len(rungs) == 0 {
		rungs = []Rung{{Height: s.D.Profile.Height, VideoKbps: s.D.Profile.VideoKbps}}
	}
	if s.Stdin != nil {
		// setpts runs on software and hardware frames alike, so it goes first.
		graph.pre = liveVideoClamp + "," + graph.pre
	}
	args = append(args, "-filter_complex", graph.build(rungs))
	for i := range rungs {
		args = append(args, "-map", fmt.Sprintf("[v%d]", i))
	}
	aac := l.AACTracks()
	for i := range aac {
		args = append(args, "-map", fmt.Sprintf("0:a:%d", i))
	}
	for _, i := range l.AC3Indexes() {
		args = append(args, "-map", fmt.Sprintf("0:a:%d", i))
	}
	if l.Captions {
		args = append(args, "-map", "1:s:0")
	}

	args = append(args, "-c:v", s.D.VideoEncoder)
	if s.D.VideoCodec != "hevc" {
		// High profile, as the master's CODECS (avc1.640029) says. No -level:
		// FFmpeg 5.1's h264_qsv has no level option, so the generic integer
		// one turns "4.1" into 4 (not a valid MFX level); encoders pick a
		// level that fits, and 4.1 is the ceiling for these rungs.
		args = append(args, "-profile:v", "high")
	}
	for i, r := range rungs {
		args = append(args,
			fmt.Sprintf("-b:v:%d", i), fmt.Sprintf("%dk", r.VideoKbps),
			fmt.Sprintf("-maxrate:v:%d", i), fmt.Sprintf("%dk", r.VideoKbps*12/10),
			fmt.Sprintf("-bufsize:v:%d", i), fmt.Sprintf("%dk", r.VideoKbps*2),
		)
	}
	args = append(args, "-g", "120", "-force_key_frames", "expr:gte(t,n_forced*4)")
	args = append(args, encoderExtras(s.D)...)
	if len(rungs) > 1 {
		// Rung switches need every segment to start on an IDR frame.
		switch s.D.VideoEncoder {
		case "h264_qsv":
			args = append(args, "-forced_idr", "1")
		case "h264_nvenc":
			args = append(args, "-forced-idr", "1")
		}
	}
	if l.Captions {
		switch s.D.VideoEncoder {
		case "libx264", "h264_qsv", "h264_nvenc", "hevc_nvenc":
			// The WebVTT rendition carries captions; in-band A53 would show twice.
			args = append(args, "-a53cc", "0")
		}
	} else if l.InbandCaptions {
		switch s.D.VideoEncoder {
		case "libx264", "h264_nvenc", "hevc_nvenc", "h264_qsv":
			// The master declares CC1 in the video: pin the default on.
			// VAAPI's -sei includes a53_cc by default (FFmpeg 6.0+).
			args = append(args, "-a53cc", "1")
		}
	}

	akbps := l.AudioKbps
	if akbps == 0 {
		akbps = s.D.Profile.AudioKbps
	}
	n := 0
	for range aac {
		args = append(args,
			fmt.Sprintf("-c:a:%d", n), "aac",
			fmt.Sprintf("-ac:a:%d", n), strconv.Itoa(aacGroupChannels),
			fmt.Sprintf("-b:a:%d", n), fmt.Sprintf("%dk", akbps),
		)
		if s.Stdin != nil {
			args = append(args, fmt.Sprintf("-filter:a:%d", n), liveAudioClamp+","+liveAudioFilter)
		}
		n++
	}
	for range l.AC3Indexes() {
		if s.Stdin != nil {
			// Live: re-encode so the filter can fill holes (a copy can't be
			// filtered). The encoder would keep the first layout it decodes,
			// so output is pinned to the group's advertised 6 channels: 2.0
			// broadcast audio is upmixed (FL/FR, other channels silent).
			args = append(args, fmt.Sprintf("-c:a:%d", n), "ac3",
				fmt.Sprintf("-ac:a:%d", n), strconv.Itoa(ac3GroupChannels),
				fmt.Sprintf("-b:a:%d", n), "384k",
				fmt.Sprintf("-filter:a:%d", n), liveAudioClamp+","+liveAudioFilter)
		} else {
			args = append(args, fmt.Sprintf("-c:a:%d", n), "copy")
		}
		n++
	}
	if l.Captions {
		args = append(args, "-c:s", "webvtt")
	}

	listSize := s.HLSListSize
	if listSize == 0 {
		listSize = DefaultHLSListSize
	}

	segSec, playlistType := "4", []string{}
	if s.VOD {
		segSec, listSize, playlistType = "6", 0, []string{"-hls_playlist_type", "vod"}
	}
	args = append(args, "-f", "hls", "-hls_time", segSec, "-hls_list_size", fmt.Sprintf("%d", listSize))
	args = append(args, playlistType...)
	args = append(args,
		"-hls_flags", hlsFlags,
		"-hls_segment_type", "mpegts",
		"-hls_segment_filename", filepath.Join(s.OutDir, "%v_%05d.ts"),
		"-var_stream_map", l.withRungs(rungs).VarStreamMap(),
		filepath.Join(s.OutDir, "%v.m3u8"),
	)
	return args
}

// Command builds an *exec.Cmd for the job with Stdout/Stderr logged under a
// fixed "ffmpeg: " prefix. Separate writers avoid races if both streams write.
// When s.Stdin is set, it is wired to cmd.Stdin for pipe:0 input.
func Command(ctx context.Context, ffmpegPath string, s JobSpec) *exec.Cmd {
	cmd := exec.CommandContext(ctx, ffmpegPath, BuildArgs(s)...)
	cmd.Stdout = &prefixLogWriter{prefix: "ffmpeg: "}
	cmd.Stderr = &prefixLogWriter{prefix: "ffmpeg: "}
	if s.Stdin != nil {
		cmd.Stdin = s.Stdin
	}
	return cmd
}

func inputHWAccel(b Backend) []string {
	switch b {
	case BackendQSV:
		return []string{
			"-init_hw_device", "qsv=hw",
			"-hwaccel", "qsv",
			"-hwaccel_output_format", "qsv",
			"-c:v", "mpeg2_qsv",
		}
	case BackendNVENC:
		return []string{
			"-hwaccel", "cuda",
			"-hwaccel_output_format", "cuda",
		}
	case BackendVAAPI:
		return []string{
			"-init_hw_device", "vaapi=va:/dev/dri/renderD128",
			"-hwaccel", "vaapi",
			"-hwaccel_output_format", "vaapi",
		}
	default:
		// videotoolbox / software: software decode
		return nil
	}
}

// graphSpec is the video filter graph for one backend; pre (filters ending
// in ",") runs first on [0:v] and post (",filters") after each rung's scaler.
type graphSpec struct {
	backend   Backend
	pre, post string
}

// build deinterlaces once and scales each rung; labels [v0]….
// One rung keeps the single filter chain proven in production.
func (g graphSpec) build(rungs []Rung) string {
	deint, scale := filterParts(g.backend)
	if len(rungs) == 1 {
		return fmt.Sprintf("[0:v]%s%s%s[v0]", g.pre, singleChain(g.backend, deint, scale(rungs[0].Height)), g.post)
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "[0:v]%s%s,split=%d", g.pre, deint, len(rungs))
	for i := range rungs {
		fmt.Fprintf(&sb, "[s%d]", i)
	}
	for i, r := range rungs {
		fmt.Fprintf(&sb, ";[s%d]%s%s[v%d]", i, scale(r.Height), g.post, i)
	}
	return sb.String()
}

func filterParts(b Backend) (string, func(int) string) {
	switch b {
	case BackendQSV:
		// No scale_mode: FFmpeg 5.1 (the image's bookworm build) rejects named
		// values like "hq" and ignores the option entirely under its MSDK.
		// Width is an explicit even, aspect-preserving expression: 5.1's
		// vpp_qsv has no "-1 = keep aspect" and turns w=-1 into a 0-wide
		// frame ("Picture size 0x1088 is invalid").
		return "vpp_qsv=deinterlace=2", func(h int) string { return fmt.Sprintf("vpp_qsv=w=trunc(iw*%d/ih/2)*2:h=%d", h, h) }
	case BackendNVENC:
		return "yadif_cuda=0:-1:0", func(h int) string { return fmt.Sprintf("scale_cuda=-2:%d", h) }
	case BackendVAAPI:
		return "deinterlace_vaapi=rate=frame", func(h int) string { return fmt.Sprintf("scale_vaapi=w=-2:h=%d", h) }
	default:
		// videotoolbox / software
		return "yadif=0:-1:0", func(h int) string { return fmt.Sprintf("scale=-2:%d", h) }
	}
}

func singleChain(b Backend, deint, scale string) string {
	if b == BackendQSV {
		// One vpp_qsv does both, exactly as before ladders existed.
		return "vpp_qsv=deinterlace=2:" + strings.TrimPrefix(scale, "vpp_qsv=")
	}
	return deint + "," + scale
}

func encoderExtras(d Decision) []string {
	switch d.VideoEncoder {
	case "libx264":
		return []string{"-preset", "veryfast"}
	case "h264_qsv":
		return []string{"-preset", "veryfast"}
	case "h264_nvenc":
		return []string{"-preset", "p4"}
	case "h264_videotoolbox":
		// -a53cc 0: VideoToolbox's closed-caption SEI is malformed ("Unexpected
		// end of SEI NAL Unit") and AVPlayer rejects the whole stream with
		// CoreMediaErrorDomain -12971. Seen with FFmpeg 8.0.1 on ATSC input.
		return []string{"-realtime", "1", "-a53cc", "0"}
	case "hevc_videotoolbox":
		return []string{"-realtime", "1"}
	default:
		// vaapi and others: none
		return nil
	}
}

// prefixLogWriter logs each complete line with a fixed prefix. Partial lines
// are buffered across Write calls.
type prefixLogWriter struct {
	prefix string
	buf    bytes.Buffer
}

func (w *prefixLogWriter) Write(p []byte) (int, error) {
	w.buf.Write(p)
	for {
		line, err := w.buf.ReadString('\n')
		if err != nil {
			// put incomplete line back
			w.buf.WriteString(line)
			break
		}
		line = strings.TrimRight(line, "\r\n")
		if line != "" {
			log.Print(w.prefix, line)
		}
	}
	return len(p), nil
}
