package transcode_test

import (
	"context"
	"io"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/ajthom90/bowtie/server/internal/transcode"
)

// nonNilStdin is a non-nil io.Reader used only to flip BuildArgs into pipe:0 mode.
// Content is irrelevant for argv goldens.
func nonNilStdin() io.Reader {
	return strings.NewReader("")
}

func TestBuildArgsSoftwareAAC(t *testing.T) {
	out := "/tmp/out"
	s := transcode.JobSpec{
		InputURL: "http://hdhr/auto/v7.1",
		OutDir:   out,
		D: transcode.Decision{
			VideoCodec:   "h264",
			VideoEncoder: "libx264",
			AudioCopy:    false,
			Profile:      transcode.Profile{Name: "low", Height: 480, VideoKbps: 1500, AudioKbps: 96},
			Backend:      transcode.BackendSoftware,
		},
	}
	got := transcode.BuildArgs(s)
	want := []string{
		"-hide_banner", "-loglevel", "warning", "-nostats",
		"-i", "http://hdhr/auto/v7.1",
		"-filter_complex", "[0:v]yadif=0:-1:0,scale=-2:480[v0]",
		"-map", "[v0]", "-map", "0:a:0",
		"-c:v", "libx264", "-profile:v", "high",
		"-b:v:0", "1500k", "-maxrate:v:0", "1800k", "-bufsize:v:0", "3000k",
		"-g", "120", "-force_key_frames", "expr:gte(t,n_forced*4)",
		"-preset", "veryfast",
		"-c:a:0", "aac", "-ac:a:0", "2", "-b:a:0", "96k",
		"-f", "hls", "-hls_time", "4", "-hls_list_size", "30",
		"-hls_flags", "delete_segments+temp_file+omit_endlist+program_date_time",
		"-hls_segment_type", "mpegts",
		"-hls_segment_filename", filepath.Join(out, "%v_%05d.ts"),
		"-var_stream_map", "v:0,name:v480 a:0,agroup:aac,name:aac0",
		filepath.Join(out, "%v.m3u8"),
	}
	assertArgs(t, got, want)
}

func TestBuildArgsSoftwareAudioCopy(t *testing.T) {
	out := "/tmp/out"
	s := transcode.JobSpec{
		InputURL: "http://hdhr/auto/v7.1",
		OutDir:   out,
		D: transcode.Decision{
			VideoCodec:   "h264",
			VideoEncoder: "libx264",
			AudioCopy:    true,
			Profile:      transcode.Profile{Name: "high", Height: 720, VideoKbps: 4000, AudioKbps: 160},
			Backend:      transcode.BackendSoftware,
		},
	}
	got := transcode.BuildArgs(s)
	want := []string{
		"-hide_banner", "-loglevel", "warning", "-nostats",
		"-i", "http://hdhr/auto/v7.1",
		"-filter_complex", "[0:v]yadif=0:-1:0,scale=-2:720[v0]",
		"-map", "[v0]", "-map", "0:a:0",
		"-c:v", "libx264", "-profile:v", "high",
		"-b:v:0", "4000k", "-maxrate:v:0", "4800k", "-bufsize:v:0", "8000k",
		"-g", "120", "-force_key_frames", "expr:gte(t,n_forced*4)",
		"-preset", "veryfast",
		"-c:a:0", "aac", "-ac:a:0", "2", "-b:a:0", "160k",
		"-f", "hls", "-hls_time", "4", "-hls_list_size", "30",
		"-hls_flags", "delete_segments+temp_file+omit_endlist+program_date_time",
		"-hls_segment_type", "mpegts",
		"-hls_segment_filename", filepath.Join(out, "%v_%05d.ts"),
		"-var_stream_map", "v:0,name:v720 a:0,agroup:aac,name:aac0",
		filepath.Join(out, "%v.m3u8"),
	}
	assertArgs(t, got, want)
}

func TestBuildArgsVideoToolbox(t *testing.T) {
	out := "/tmp/out"
	s := transcode.JobSpec{
		InputURL: "http://hdhr/auto/v7.1",
		OutDir:   out,
		D: transcode.Decision{
			VideoCodec:   "h264",
			VideoEncoder: "h264_videotoolbox",
			AudioCopy:    false,
			Profile:      transcode.Profile{Name: "low", Height: 480, VideoKbps: 1500, AudioKbps: 96},
			Backend:      transcode.BackendVideoToolbox,
		},
	}
	got := transcode.BuildArgs(s)
	want := []string{
		"-hide_banner", "-loglevel", "warning", "-nostats",
		"-i", "http://hdhr/auto/v7.1",
		"-filter_complex", "[0:v]yadif=0:-1:0,scale=-2:480[v0]",
		"-map", "[v0]", "-map", "0:a:0",
		"-c:v", "h264_videotoolbox", "-profile:v", "high",
		"-b:v:0", "1500k", "-maxrate:v:0", "1800k", "-bufsize:v:0", "3000k",
		"-g", "120", "-force_key_frames", "expr:gte(t,n_forced*4)",
		"-realtime", "1", "-a53cc", "0",
		"-c:a:0", "aac", "-ac:a:0", "2", "-b:a:0", "96k",
		"-f", "hls", "-hls_time", "4", "-hls_list_size", "30",
		"-hls_flags", "delete_segments+temp_file+omit_endlist+program_date_time",
		"-hls_segment_type", "mpegts",
		"-hls_segment_filename", filepath.Join(out, "%v_%05d.ts"),
		"-var_stream_map", "v:0,name:v480 a:0,agroup:aac,name:aac0",
		filepath.Join(out, "%v.m3u8"),
	}
	assertArgs(t, got, want)
}

func TestBuildArgsQSV(t *testing.T) {
	out := "/tmp/out"
	s := transcode.JobSpec{
		InputURL: "http://hdhr/auto/v7.1",
		OutDir:   out,
		D: transcode.Decision{
			VideoCodec:   "h264",
			VideoEncoder: "h264_qsv",
			AudioCopy:    false,
			Profile:      transcode.Profile{Name: "low", Height: 480, VideoKbps: 1500, AudioKbps: 96},
			Backend:      transcode.BackendQSV,
		},
	}
	got := transcode.BuildArgs(s)
	want := []string{
		"-hide_banner", "-loglevel", "warning", "-nostats",
		"-init_hw_device", "qsv=hw", "-hwaccel", "qsv", "-hwaccel_output_format", "qsv", "-c:v", "mpeg2_qsv",
		"-i", "http://hdhr/auto/v7.1",
		"-filter_complex", "[0:v]vpp_qsv=deinterlace=2:w=trunc(iw*480/ih/2)*2:h=480[v0]",
		"-map", "[v0]", "-map", "0:a:0",
		"-c:v", "h264_qsv", "-profile:v", "high",
		"-b:v:0", "1500k", "-maxrate:v:0", "1800k", "-bufsize:v:0", "3000k",
		"-g", "120", "-force_key_frames", "expr:gte(t,n_forced*4)",
		"-preset", "veryfast",
		"-c:a:0", "aac", "-ac:a:0", "2", "-b:a:0", "96k",
		"-f", "hls", "-hls_time", "4", "-hls_list_size", "30",
		"-hls_flags", "delete_segments+temp_file+omit_endlist+program_date_time",
		"-hls_segment_type", "mpegts",
		"-hls_segment_filename", filepath.Join(out, "%v_%05d.ts"),
		"-var_stream_map", "v:0,name:v480 a:0,agroup:aac,name:aac0",
		filepath.Join(out, "%v.m3u8"),
	}
	assertArgs(t, got, want)
}

func TestBuildArgsVAAPI(t *testing.T) {
	out := "/tmp/out"
	s := transcode.JobSpec{
		InputURL: "http://hdhr/auto/v7.1",
		OutDir:   out,
		D: transcode.Decision{
			VideoCodec:   "h264",
			VideoEncoder: "h264_vaapi",
			AudioCopy:    false,
			Profile:      transcode.Profile{Name: "medium", Height: 720, VideoKbps: 2500, AudioKbps: 128},
			Backend:      transcode.BackendVAAPI,
		},
	}
	got := transcode.BuildArgs(s)
	want := []string{
		"-hide_banner", "-loglevel", "warning", "-nostats",
		"-init_hw_device", "vaapi=va:/dev/dri/renderD128", "-hwaccel", "vaapi", "-hwaccel_output_format", "vaapi",
		"-i", "http://hdhr/auto/v7.1",
		"-filter_complex", "[0:v]deinterlace_vaapi=rate=frame,scale_vaapi=w=-2:h=720[v0]",
		"-map", "[v0]", "-map", "0:a:0",
		"-c:v", "h264_vaapi", "-profile:v", "high",
		"-b:v:0", "2500k", "-maxrate:v:0", "3000k", "-bufsize:v:0", "5000k",
		"-g", "120", "-force_key_frames", "expr:gte(t,n_forced*4)",
		"-c:a:0", "aac", "-ac:a:0", "2", "-b:a:0", "128k",
		"-f", "hls", "-hls_time", "4", "-hls_list_size", "30",
		"-hls_flags", "delete_segments+temp_file+omit_endlist+program_date_time",
		"-hls_segment_type", "mpegts",
		"-hls_segment_filename", filepath.Join(out, "%v_%05d.ts"),
		"-var_stream_map", "v:0,name:v720 a:0,agroup:aac,name:aac0",
		filepath.Join(out, "%v.m3u8"),
	}
	assertArgs(t, got, want)
}

func TestBuildArgsNVENC(t *testing.T) {
	out := "/tmp/out"
	s := transcode.JobSpec{
		InputURL: "http://hdhr/auto/v7.1",
		OutDir:   out,
		D: transcode.Decision{
			VideoCodec:   "h264",
			VideoEncoder: "h264_nvenc",
			AudioCopy:    false,
			Profile:      transcode.Profile{Name: "low", Height: 480, VideoKbps: 1500, AudioKbps: 96},
			Backend:      transcode.BackendNVENC,
		},
	}
	got := transcode.BuildArgs(s)
	want := []string{
		"-hide_banner", "-loglevel", "warning", "-nostats",
		"-hwaccel", "cuda", "-hwaccel_output_format", "cuda",
		"-i", "http://hdhr/auto/v7.1",
		"-filter_complex", "[0:v]yadif_cuda=0:-1:0,scale_cuda=-2:480[v0]",
		"-map", "[v0]", "-map", "0:a:0",
		"-c:v", "h264_nvenc", "-profile:v", "high",
		"-b:v:0", "1500k", "-maxrate:v:0", "1800k", "-bufsize:v:0", "3000k",
		"-g", "120", "-force_key_frames", "expr:gte(t,n_forced*4)",
		"-preset", "p4",
		"-c:a:0", "aac", "-ac:a:0", "2", "-b:a:0", "96k",
		"-f", "hls", "-hls_time", "4", "-hls_list_size", "30",
		"-hls_flags", "delete_segments+temp_file+omit_endlist+program_date_time",
		"-hls_segment_type", "mpegts",
		"-hls_segment_filename", filepath.Join(out, "%v_%05d.ts"),
		"-var_stream_map", "v:0,name:v480 a:0,agroup:aac,name:aac0",
		filepath.Join(out, "%v.m3u8"),
	}
	assertArgs(t, got, want)
}

func TestCommandReturnsCmd(t *testing.T) {
	s := transcode.JobSpec{
		InputURL: "http://example/in",
		OutDir:   "/tmp/out",
		D: transcode.Decision{
			VideoCodec:   "h264",
			VideoEncoder: "libx264",
			Profile:      transcode.Profile{Name: "low", Height: 480, VideoKbps: 1500, AudioKbps: 96},
			Backend:      transcode.BackendSoftware,
		},
	}
	cmd := transcode.Command(context.Background(), "/usr/bin/ffmpeg", s)
	if cmd == nil {
		t.Fatal("Command returned nil")
	}
	if cmd.Path != "/usr/bin/ffmpeg" && (len(cmd.Args) == 0 || cmd.Args[0] != "/usr/bin/ffmpeg") {
		// Path may be resolved; Args[0] is the executable.
		t.Logf("cmd.Path=%q cmd.Args[0]=%q", cmd.Path, cmd.Args[0])
	}
	if len(cmd.Args) < 2 {
		t.Fatalf("cmd.Args too short: %v", cmd.Args)
	}
	// Args[0] is the binary path; remaining match BuildArgs.
	want := append([]string{cmd.Args[0]}, transcode.BuildArgs(s)...)
	if !reflect.DeepEqual(cmd.Args, want) {
		t.Errorf("Command args mismatch\ngot:  %v\nwant: %v", cmd.Args, want)
	}
	if cmd.Stdout == nil || cmd.Stderr == nil {
		t.Error("Command should wire Stdout and Stderr to a prefixed logger")
	}
	if cmd.Stdin != nil {
		t.Error("Command should leave Stdin nil when JobSpec.Stdin is nil (URL mode)")
	}
}

// TestCommandWiresStdin documents that non-nil JobSpec.Stdin is attached to the Cmd.
func TestCommandWiresStdin(t *testing.T) {
	r := nonNilStdin()
	s := transcode.JobSpec{
		InputURL: "http://example/in", // ignored when Stdin set
		OutDir:   "/tmp/out",
		Stdin:    r,
		D: transcode.Decision{
			VideoCodec:   "h264",
			VideoEncoder: "libx264",
			Profile:      transcode.Profile{Name: "low", Height: 480, VideoKbps: 1500, AudioKbps: 96},
			Backend:      transcode.BackendSoftware,
		},
	}
	cmd := transcode.Command(context.Background(), "/usr/bin/ffmpeg", s)
	if cmd.Stdin != r {
		t.Fatalf("Command Stdin = %v, want the JobSpec.Stdin reader", cmd.Stdin)
	}
	// Args must use pipe:0 mode (not the URL).
	if !containsAdjacent(cmd.Args, "-i", "pipe:0") {
		t.Fatalf("Command args should include -i pipe:0; got %v", cmd.Args)
	}
	if !containsAdjacent(cmd.Args, "-fflags", "+discardcorrupt+genpts") {
		t.Fatalf("Command args should include -fflags +discardcorrupt+genpts; got %v", cmd.Args)
	}
	for _, a := range cmd.Args {
		if a == "http://example/in" {
			t.Fatalf("URL must not appear in args when Stdin is set; got %v", cmd.Args)
		}
	}
}

// TestBuildArgsStdinPipeAcrossBackends is Task 3: when Stdin is set, all five
// backends emit the hardened live input (hw flags unchanged; URL absent).
func TestBuildArgsStdinPipeAcrossBackends(t *testing.T) {
	out := "/tmp/out"
	stdin := nonNilStdin()

	type caseSpec struct {
		name string
		s    transcode.JobSpec
		want []string
	}
	cases := []caseSpec{
		{
			name: "software",
			s: transcode.JobSpec{
				InputURL: "http://hdhr/auto/v7.1", OutDir: out, Stdin: stdin,
				D: transcode.Decision{
					VideoCodec: "h264", VideoEncoder: "libx264", AudioCopy: false,
					Profile: transcode.Profile{Name: "low", Height: 480, VideoKbps: 1500, AudioKbps: 96},
					Backend: transcode.BackendSoftware,
				},
			},
			want: []string{
				"-hide_banner", "-loglevel", "warning", "-nostats",
				"-thread_queue_size", "1024", "-probesize", "20M",
				"-fflags", "+discardcorrupt+genpts", "-err_detect", "ignore_err", "-i", "pipe:0",
				"-filter_complex", "[0:v]" + clampV + ",yadif=0:-1:0,scale=-2:480[v0]",
				"-map", "[v0]", "-map", "0:a:0",
				"-c:v", "libx264", "-profile:v", "high",
				"-b:v:0", "1500k", "-maxrate:v:0", "1800k", "-bufsize:v:0", "3000k",
				"-g", "120", "-force_key_frames", "expr:gte(t,n_forced*4)",
				"-preset", "veryfast",
				"-c:a:0", "aac", "-ac:a:0", "2", "-b:a:0", "96k",
				"-filter:a:0", liveAudio,
				"-f", "hls", "-hls_time", "4", "-hls_list_size", "30",
				"-hls_flags", "delete_segments+temp_file+omit_endlist+program_date_time",
				"-hls_segment_type", "mpegts",
				"-hls_segment_filename", filepath.Join(out, "%v_%05d.ts"),
				"-var_stream_map", "v:0,name:v480 a:0,agroup:aac,name:aac0",
				filepath.Join(out, "%v.m3u8"),
			},
		},
		{
			name: "videotoolbox",
			s: transcode.JobSpec{
				InputURL: "http://hdhr/auto/v7.1", OutDir: out, Stdin: stdin,
				D: transcode.Decision{
					VideoCodec: "h264", VideoEncoder: "h264_videotoolbox", AudioCopy: false,
					Profile: transcode.Profile{Name: "low", Height: 480, VideoKbps: 1500, AudioKbps: 96},
					Backend: transcode.BackendVideoToolbox,
				},
			},
			want: []string{
				"-hide_banner", "-loglevel", "warning", "-nostats",
				"-thread_queue_size", "1024", "-probesize", "20M",
				"-fflags", "+discardcorrupt+genpts", "-err_detect", "ignore_err", "-i", "pipe:0",
				"-filter_complex", "[0:v]" + clampV + ",yadif=0:-1:0,scale=-2:480[v0]",
				"-map", "[v0]", "-map", "0:a:0",
				"-c:v", "h264_videotoolbox", "-profile:v", "high",
				"-b:v:0", "1500k", "-maxrate:v:0", "1800k", "-bufsize:v:0", "3000k",
				"-g", "120", "-force_key_frames", "expr:gte(t,n_forced*4)",
				"-realtime", "1", "-a53cc", "0",
				"-c:a:0", "aac", "-ac:a:0", "2", "-b:a:0", "96k",
				"-filter:a:0", liveAudio,
				"-f", "hls", "-hls_time", "4", "-hls_list_size", "30",
				"-hls_flags", "delete_segments+temp_file+omit_endlist+program_date_time",
				"-hls_segment_type", "mpegts",
				"-hls_segment_filename", filepath.Join(out, "%v_%05d.ts"),
				"-var_stream_map", "v:0,name:v480 a:0,agroup:aac,name:aac0",
				filepath.Join(out, "%v.m3u8"),
			},
		},
		{
			name: "qsv",
			s: transcode.JobSpec{
				InputURL: "http://hdhr/auto/v7.1", OutDir: out, Stdin: stdin,
				D: transcode.Decision{
					VideoCodec: "h264", VideoEncoder: "h264_qsv", AudioCopy: false,
					Profile: transcode.Profile{Name: "low", Height: 480, VideoKbps: 1500, AudioKbps: 96},
					Backend: transcode.BackendQSV,
				},
			},
			want: []string{
				"-hide_banner", "-loglevel", "warning", "-nostats",
				"-init_hw_device", "qsv=hw", "-hwaccel", "qsv", "-hwaccel_output_format", "qsv", "-c:v", "mpeg2_qsv",
				"-thread_queue_size", "1024", "-probesize", "20M",
				"-fflags", "+discardcorrupt+genpts", "-err_detect", "ignore_err", "-i", "pipe:0",
				"-filter_complex", "[0:v]" + clampV + ",vpp_qsv=deinterlace=2:w=trunc(iw*480/ih/2)*2:h=480[v0]",
				"-map", "[v0]", "-map", "0:a:0",
				"-c:v", "h264_qsv", "-profile:v", "high",
				"-b:v:0", "1500k", "-maxrate:v:0", "1800k", "-bufsize:v:0", "3000k",
				"-g", "120", "-force_key_frames", "expr:gte(t,n_forced*4)",
				"-preset", "veryfast",
				"-c:a:0", "aac", "-ac:a:0", "2", "-b:a:0", "96k",
				"-filter:a:0", liveAudio,
				"-f", "hls", "-hls_time", "4", "-hls_list_size", "30",
				"-hls_flags", "delete_segments+temp_file+omit_endlist+program_date_time",
				"-hls_segment_type", "mpegts",
				"-hls_segment_filename", filepath.Join(out, "%v_%05d.ts"),
				"-var_stream_map", "v:0,name:v480 a:0,agroup:aac,name:aac0",
				filepath.Join(out, "%v.m3u8"),
			},
		},
		{
			name: "vaapi",
			s: transcode.JobSpec{
				InputURL: "http://hdhr/auto/v7.1", OutDir: out, Stdin: stdin,
				D: transcode.Decision{
					VideoCodec: "h264", VideoEncoder: "h264_vaapi", AudioCopy: false,
					Profile: transcode.Profile{Name: "medium", Height: 720, VideoKbps: 2500, AudioKbps: 128},
					Backend: transcode.BackendVAAPI,
				},
			},
			want: []string{
				"-hide_banner", "-loglevel", "warning", "-nostats",
				"-init_hw_device", "vaapi=va:/dev/dri/renderD128", "-hwaccel", "vaapi", "-hwaccel_output_format", "vaapi",
				"-thread_queue_size", "1024", "-probesize", "20M",
				"-fflags", "+discardcorrupt+genpts", "-err_detect", "ignore_err", "-i", "pipe:0",
				"-filter_complex", "[0:v]" + clampV + ",deinterlace_vaapi=rate=frame,scale_vaapi=w=-2:h=720[v0]",
				"-map", "[v0]", "-map", "0:a:0",
				"-c:v", "h264_vaapi", "-profile:v", "high",
				"-b:v:0", "2500k", "-maxrate:v:0", "3000k", "-bufsize:v:0", "5000k",
				"-g", "120", "-force_key_frames", "expr:gte(t,n_forced*4)",
				"-c:a:0", "aac", "-ac:a:0", "2", "-b:a:0", "128k",
				"-filter:a:0", liveAudio,
				"-f", "hls", "-hls_time", "4", "-hls_list_size", "30",
				"-hls_flags", "delete_segments+temp_file+omit_endlist+program_date_time",
				"-hls_segment_type", "mpegts",
				"-hls_segment_filename", filepath.Join(out, "%v_%05d.ts"),
				"-var_stream_map", "v:0,name:v720 a:0,agroup:aac,name:aac0",
				filepath.Join(out, "%v.m3u8"),
			},
		},
		{
			name: "nvenc",
			s: transcode.JobSpec{
				InputURL: "http://hdhr/auto/v7.1", OutDir: out, Stdin: stdin,
				D: transcode.Decision{
					VideoCodec: "h264", VideoEncoder: "h264_nvenc", AudioCopy: false,
					Profile: transcode.Profile{Name: "low", Height: 480, VideoKbps: 1500, AudioKbps: 96},
					Backend: transcode.BackendNVENC,
				},
			},
			want: []string{
				"-hide_banner", "-loglevel", "warning", "-nostats",
				"-hwaccel", "cuda", "-hwaccel_output_format", "cuda",
				"-thread_queue_size", "1024", "-probesize", "20M",
				"-fflags", "+discardcorrupt+genpts", "-err_detect", "ignore_err", "-i", "pipe:0",
				"-filter_complex", "[0:v]" + clampV + ",yadif_cuda=0:-1:0,scale_cuda=-2:480[v0]",
				"-map", "[v0]", "-map", "0:a:0",
				"-c:v", "h264_nvenc", "-profile:v", "high",
				"-b:v:0", "1500k", "-maxrate:v:0", "1800k", "-bufsize:v:0", "3000k",
				"-g", "120", "-force_key_frames", "expr:gte(t,n_forced*4)",
				"-preset", "p4",
				"-c:a:0", "aac", "-ac:a:0", "2", "-b:a:0", "96k",
				"-filter:a:0", liveAudio,
				"-f", "hls", "-hls_time", "4", "-hls_list_size", "30",
				"-hls_flags", "delete_segments+temp_file+omit_endlist+program_date_time",
				"-hls_segment_type", "mpegts",
				"-hls_segment_filename", filepath.Join(out, "%v_%05d.ts"),
				"-var_stream_map", "v:0,name:v480 a:0,agroup:aac,name:aac0",
				filepath.Join(out, "%v.m3u8"),
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assertArgs(t, transcode.BuildArgs(tc.s), tc.want)
		})
	}
}

// TestHLSListSizeDefaultZero documents that HLSListSize 0 → 30 (legacy default).
func TestHLSListSizeDefaultZero(t *testing.T) {
	s := transcode.JobSpec{
		InputURL:    "http://hdhr/auto/v7.1",
		OutDir:      "/tmp/out",
		HLSListSize: 0,
		D: transcode.Decision{
			VideoCodec:   "h264",
			VideoEncoder: "libx264",
			AudioCopy:    false,
			Profile:      transcode.Profile{Name: "low", Height: 480, VideoKbps: 1500, AudioKbps: 96},
			Backend:      transcode.BackendSoftware,
		},
	}
	got := transcode.BuildArgs(s)
	if !containsAdjacent(got, "-hls_list_size", "30") {
		t.Fatalf("HLSListSize 0 should emit -hls_list_size 30; args=%v", got)
	}
}

// TestHLSListSize225AcrossBackends is A8: non-default (225 = 15 min) goldens
// across all five backends — full argv must match including list size.
func TestHLSListSize225AcrossBackends(t *testing.T) {
	out := "/tmp/out"
	const listSize = 225

	type caseSpec struct {
		name string
		s    transcode.JobSpec
		want []string
	}
	cases := []caseSpec{
		{
			name: "software",
			s: transcode.JobSpec{
				InputURL: "http://hdhr/auto/v7.1", OutDir: out, HLSListSize: listSize,
				D: transcode.Decision{
					VideoCodec: "h264", VideoEncoder: "libx264", AudioCopy: false,
					Profile: transcode.Profile{Name: "low", Height: 480, VideoKbps: 1500, AudioKbps: 96},
					Backend: transcode.BackendSoftware,
				},
			},
			want: []string{
				"-hide_banner", "-loglevel", "warning", "-nostats",
				"-i", "http://hdhr/auto/v7.1",
				"-filter_complex", "[0:v]yadif=0:-1:0,scale=-2:480[v0]",
				"-map", "[v0]", "-map", "0:a:0",
				"-c:v", "libx264", "-profile:v", "high",
				"-b:v:0", "1500k", "-maxrate:v:0", "1800k", "-bufsize:v:0", "3000k",
				"-g", "120", "-force_key_frames", "expr:gte(t,n_forced*4)",
				"-preset", "veryfast",
				"-c:a:0", "aac", "-ac:a:0", "2", "-b:a:0", "96k",
				"-f", "hls", "-hls_time", "4", "-hls_list_size", "225",
				"-hls_flags", "delete_segments+temp_file+omit_endlist+program_date_time",
				"-hls_segment_type", "mpegts",
				"-hls_segment_filename", filepath.Join(out, "%v_%05d.ts"),
				"-var_stream_map", "v:0,name:v480 a:0,agroup:aac,name:aac0",
				filepath.Join(out, "%v.m3u8"),
			},
		},
		{
			name: "videotoolbox",
			s: transcode.JobSpec{
				InputURL: "http://hdhr/auto/v7.1", OutDir: out, HLSListSize: listSize,
				D: transcode.Decision{
					VideoCodec: "h264", VideoEncoder: "h264_videotoolbox", AudioCopy: false,
					Profile: transcode.Profile{Name: "low", Height: 480, VideoKbps: 1500, AudioKbps: 96},
					Backend: transcode.BackendVideoToolbox,
				},
			},
			want: []string{
				"-hide_banner", "-loglevel", "warning", "-nostats",
				"-i", "http://hdhr/auto/v7.1",
				"-filter_complex", "[0:v]yadif=0:-1:0,scale=-2:480[v0]",
				"-map", "[v0]", "-map", "0:a:0",
				"-c:v", "h264_videotoolbox", "-profile:v", "high",
				"-b:v:0", "1500k", "-maxrate:v:0", "1800k", "-bufsize:v:0", "3000k",
				"-g", "120", "-force_key_frames", "expr:gte(t,n_forced*4)",
				"-realtime", "1", "-a53cc", "0",
				"-c:a:0", "aac", "-ac:a:0", "2", "-b:a:0", "96k",
				"-f", "hls", "-hls_time", "4", "-hls_list_size", "225",
				"-hls_flags", "delete_segments+temp_file+omit_endlist+program_date_time",
				"-hls_segment_type", "mpegts",
				"-hls_segment_filename", filepath.Join(out, "%v_%05d.ts"),
				"-var_stream_map", "v:0,name:v480 a:0,agroup:aac,name:aac0",
				filepath.Join(out, "%v.m3u8"),
			},
		},
		{
			name: "qsv",
			s: transcode.JobSpec{
				InputURL: "http://hdhr/auto/v7.1", OutDir: out, HLSListSize: listSize,
				D: transcode.Decision{
					VideoCodec: "h264", VideoEncoder: "h264_qsv", AudioCopy: false,
					Profile: transcode.Profile{Name: "low", Height: 480, VideoKbps: 1500, AudioKbps: 96},
					Backend: transcode.BackendQSV,
				},
			},
			want: []string{
				"-hide_banner", "-loglevel", "warning", "-nostats",
				"-init_hw_device", "qsv=hw", "-hwaccel", "qsv", "-hwaccel_output_format", "qsv", "-c:v", "mpeg2_qsv",
				"-i", "http://hdhr/auto/v7.1",
				"-filter_complex", "[0:v]vpp_qsv=deinterlace=2:w=trunc(iw*480/ih/2)*2:h=480[v0]",
				"-map", "[v0]", "-map", "0:a:0",
				"-c:v", "h264_qsv", "-profile:v", "high",
				"-b:v:0", "1500k", "-maxrate:v:0", "1800k", "-bufsize:v:0", "3000k",
				"-g", "120", "-force_key_frames", "expr:gte(t,n_forced*4)",
				"-preset", "veryfast",
				"-c:a:0", "aac", "-ac:a:0", "2", "-b:a:0", "96k",
				"-f", "hls", "-hls_time", "4", "-hls_list_size", "225",
				"-hls_flags", "delete_segments+temp_file+omit_endlist+program_date_time",
				"-hls_segment_type", "mpegts",
				"-hls_segment_filename", filepath.Join(out, "%v_%05d.ts"),
				"-var_stream_map", "v:0,name:v480 a:0,agroup:aac,name:aac0",
				filepath.Join(out, "%v.m3u8"),
			},
		},
		{
			name: "vaapi",
			s: transcode.JobSpec{
				InputURL: "http://hdhr/auto/v7.1", OutDir: out, HLSListSize: listSize,
				D: transcode.Decision{
					VideoCodec: "h264", VideoEncoder: "h264_vaapi", AudioCopy: false,
					Profile: transcode.Profile{Name: "medium", Height: 720, VideoKbps: 2500, AudioKbps: 128},
					Backend: transcode.BackendVAAPI,
				},
			},
			want: []string{
				"-hide_banner", "-loglevel", "warning", "-nostats",
				"-init_hw_device", "vaapi=va:/dev/dri/renderD128", "-hwaccel", "vaapi", "-hwaccel_output_format", "vaapi",
				"-i", "http://hdhr/auto/v7.1",
				"-filter_complex", "[0:v]deinterlace_vaapi=rate=frame,scale_vaapi=w=-2:h=720[v0]",
				"-map", "[v0]", "-map", "0:a:0",
				"-c:v", "h264_vaapi", "-profile:v", "high",
				"-b:v:0", "2500k", "-maxrate:v:0", "3000k", "-bufsize:v:0", "5000k",
				"-g", "120", "-force_key_frames", "expr:gte(t,n_forced*4)",
				"-c:a:0", "aac", "-ac:a:0", "2", "-b:a:0", "128k",
				"-f", "hls", "-hls_time", "4", "-hls_list_size", "225",
				"-hls_flags", "delete_segments+temp_file+omit_endlist+program_date_time",
				"-hls_segment_type", "mpegts",
				"-hls_segment_filename", filepath.Join(out, "%v_%05d.ts"),
				"-var_stream_map", "v:0,name:v720 a:0,agroup:aac,name:aac0",
				filepath.Join(out, "%v.m3u8"),
			},
		},
		{
			name: "nvenc",
			s: transcode.JobSpec{
				InputURL: "http://hdhr/auto/v7.1", OutDir: out, HLSListSize: listSize,
				D: transcode.Decision{
					VideoCodec: "h264", VideoEncoder: "h264_nvenc", AudioCopy: false,
					Profile: transcode.Profile{Name: "low", Height: 480, VideoKbps: 1500, AudioKbps: 96},
					Backend: transcode.BackendNVENC,
				},
			},
			want: []string{
				"-hide_banner", "-loglevel", "warning", "-nostats",
				"-hwaccel", "cuda", "-hwaccel_output_format", "cuda",
				"-i", "http://hdhr/auto/v7.1",
				"-filter_complex", "[0:v]yadif_cuda=0:-1:0,scale_cuda=-2:480[v0]",
				"-map", "[v0]", "-map", "0:a:0",
				"-c:v", "h264_nvenc", "-profile:v", "high",
				"-b:v:0", "1500k", "-maxrate:v:0", "1800k", "-bufsize:v:0", "3000k",
				"-g", "120", "-force_key_frames", "expr:gte(t,n_forced*4)",
				"-preset", "p4",
				"-c:a:0", "aac", "-ac:a:0", "2", "-b:a:0", "96k",
				"-f", "hls", "-hls_time", "4", "-hls_list_size", "225",
				"-hls_flags", "delete_segments+temp_file+omit_endlist+program_date_time",
				"-hls_segment_type", "mpegts",
				"-hls_segment_filename", filepath.Join(out, "%v_%05d.ts"),
				"-var_stream_map", "v:0,name:v480 a:0,agroup:aac,name:aac0",
				filepath.Join(out, "%v.m3u8"),
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assertArgs(t, transcode.BuildArgs(tc.s), tc.want)
		})
	}
}

func containsAdjacent(args []string, a, b string) bool {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == a && args[i+1] == b {
			return true
		}
	}
	return false
}

func assertArgs(t *testing.T, got, want []string) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("BuildArgs mismatch\ngot  (%d): %q\nwant (%d): %q", len(got), got, len(want), want)
		// Diff helper for readability.
		max := len(got)
		if len(want) > max {
			max = len(want)
		}
		for i := 0; i < max; i++ {
			var g, w string
			if i < len(got) {
				g = got[i]
			} else {
				g = "<missing>"
			}
			if i < len(want) {
				w = want[i]
			} else {
				w = "<missing>"
			}
			if g != w {
				t.Errorf("  [%d] got %q want %q", i, g, w)
			}
		}
	}
}

func TestBuildArgsAppendOnRestart(t *testing.T) {
	s := transcode.JobSpec{OutDir: "/tmp/out", Stdin: strings.NewReader(""), D: transcode.Decision{
		VideoCodec: "h264", VideoEncoder: "libx264", AudioCopy: false,
		Profile: transcode.Profile{Name: "low", Height: 480, VideoKbps: 1500, AudioKbps: 96},
		Backend: transcode.BackendSoftware,
	}}
	if got := flagValue(transcode.BuildArgs(s), "-hls_flags"); got != "delete_segments+temp_file+omit_endlist+program_date_time" {
		t.Fatalf("first start -hls_flags = %q", got)
	}
	s.Append = true
	if got := flagValue(transcode.BuildArgs(s), "-hls_flags"); got != "delete_segments+temp_file+omit_endlist+program_date_time+append_list+discont_start" {
		t.Fatalf("restart -hls_flags = %q", got)
	}
}

func flagValue(args []string, flag string) string {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == flag {
			return args[i+1]
		}
	}
	return ""
}

func TestBuildArgsLadderQSVWithAudioAndCaptions(t *testing.T) {
	out := "/tmp/out"
	s := transcode.JobSpec{
		Stdin: nonNilStdin(), OutDir: out,
		D: transcode.Decision{VideoCodec: "h264", VideoEncoder: "h264_qsv", Backend: transcode.BackendQSV,
			Profile: transcode.Profile{Name: "original", Height: 1080, VideoKbps: 8000, AudioKbps: 160}},
		Layout: transcode.Layout{
			Rungs:     transcode.Ladder(720),
			Audio:     []transcode.AudioTrack{{Lang: "eng", AC3: true}, {Lang: "spa", AC3: true}},
			AudioKbps: 128, Captions: true, AC3Copy: true, VideoCodec: "h264",
		},
	}
	got := transcode.BuildArgs(s)
	mustContainSeq(t, got, "-thread_queue_size", "1024", "-data_field", "first", "-f", "lavfi", "-i",
		"movie='pipe\\:3':format_opts='probesize=20M',"+clampV+"[out0+subcc]")
	mustContainSeq(t, got, "-filter_complex",
		"[0:v]"+clampV+",vpp_qsv=deinterlace=2,split=3[s0][s1][s2];"+
			"[s0]vpp_qsv=w=trunc(iw*720/ih/2)*2:h=720[v0];"+
			"[s1]vpp_qsv=w=trunc(iw*480/ih/2)*2:h=480[v1];"+
			"[s2]vpp_qsv=w=trunc(iw*360/ih/2)*2:h=360[v2]")
	mustContainSeq(t, got, "-map", "[v0]", "-map", "[v1]", "-map", "[v2]",
		"-map", "0:a:0", "-map", "0:a:1", "-map", "0:a:0", "-map", "0:a:1", "-map", "1:s:0")
	mustContainSeq(t, got, "-b:v:2", "700k", "-maxrate:v:2", "840k", "-bufsize:v:2", "1400k")
	mustContainSeq(t, got, "-forced_idr", "1")
	mustContainSeq(t, got, "-a53cc", "0")
	mustContainSeq(t, got, "-c:a:0", "aac", "-ac:a:0", "2", "-b:a:0", "128k", "-filter:a:0", liveAudio,
		"-c:a:1", "aac", "-ac:a:1", "2", "-b:a:1", "128k", "-filter:a:1", liveAudio,
		"-c:a:2", "ac3", "-ac:a:2", "6", "-b:a:2", "384k", "-filter:a:2", liveAudio,
		"-c:a:3", "ac3", "-ac:a:3", "6", "-b:a:3", "384k", "-filter:a:3", liveAudio)
	mustContainSeq(t, got, "-c:s", "webvtt")
	mustContainSeq(t, got, "-var_stream_map", s.Layout.VarStreamMap())
}

// mustContainSeq fails unless want appears contiguously in got.
func mustContainSeq(t *testing.T, got []string, want ...string) {
	t.Helper()
	for i := 0; i+len(want) <= len(got); i++ {
		ok := true
		for j := range want {
			if got[i+j] != want[j] {
				ok = false
				break
			}
		}
		if ok {
			return
		}
	}
	t.Fatalf("args missing %q\n%q", want, got)
}

func TestBuildArgsSingleRungQSVKeepsNoForcedIDR(t *testing.T) {
	// Production QSV single-rung path stays as proven; forced IDR only for ladders.
	s := transcode.JobSpec{Stdin: nonNilStdin(), OutDir: "/tmp/out",
		D:      transcode.Decision{VideoCodec: "h264", VideoEncoder: "h264_qsv", Backend: transcode.BackendQSV},
		Layout: transcode.Layout{Rungs: []transcode.Rung{{720, 4000}}, VideoCodec: "h264"}}
	if containsAdjacent(transcode.BuildArgs(s), "-forced_idr", "1") {
		t.Fatal("single rung must not change QSV IDR behavior")
	}
}

// No -level: FFmpeg 5.1's h264_qsv has no level option, so the generic
// integer option turns "4.1" into 4 — not a valid MFX level. Encoders pick a
// level that fits; CODECS advertises the ceiling (4.1).
func TestBuildArgsPassesNoLevel(t *testing.T) {
	for _, enc := range []string{"h264_qsv", "libx264", "h264_videotoolbox", "h264_nvenc", "h264_vaapi"} {
		s := transcode.JobSpec{Stdin: nonNilStdin(), OutDir: "/tmp/out",
			D:      transcode.Decision{VideoCodec: "h264", VideoEncoder: enc, Backend: transcode.BackendQSV},
			Layout: transcode.Layout{Rungs: []transcode.Rung{{720, 4000}}, VideoCodec: "h264"}}
		for _, a := range transcode.BuildArgs(s) {
			if a == "-level" {
				t.Fatalf("%s: -level must not be passed", enc)
			}
		}
	}
}

// VOD (DVR recordings): the whole file, kept, with an end marker.
func TestBuildArgsVOD(t *testing.T) {
	s := transcode.JobSpec{InputURL: "/r/parts.txt", OutDir: "/r/hls", VOD: true,
		D:      transcode.Decision{VideoCodec: "h264", VideoEncoder: "libx264", Backend: transcode.BackendSoftware, Profile: transcode.Profile{Height: 720, VideoKbps: 4000, AudioKbps: 160}},
		Layout: transcode.Layout{Rungs: []transcode.Rung{{720, 4000}}, VideoCodec: "h264"}}
	got := transcode.BuildArgs(s)
	mustContainSeq(t, got, "-fflags", "+discardcorrupt+genpts", "-f", "concat", "-safe", "0", "-i", "/r/parts.txt")
	mustContainSeq(t, got, "-hls_time", "6", "-hls_list_size", "0", "-hls_playlist_type", "vod", "-hls_flags", "temp_file")
	for _, a := range got {
		if strings.Contains(a, "delete_segments") || strings.Contains(a, "omit_endlist") {
			t.Fatalf("VOD must keep segments and end the playlist: %v", got)
		}
	}
}

// clampV and clampA are the live timestamp clamp (see liveVideoClamp in
// ffmpeg.go): a step backwards or over 0.5 s forwards is closed to one frame,
// and the offset it leaves is kept in st()/ld() variable 0 for later frames.
const (
	clampExpr = `'if(eq(N\,0)\,PTS\,if(gt(PTS-PREV_INPTS\,0)*lte(PTS-PREV_INPTS\,0.5/TB)\,` +
		`st(1\,PTS-PREV_INPTS)\;PTS+ld(0)\,st(0\,PREV_OUTPTS+max(ld(1)\,1)-PTS)\;PTS+ld(0)))'`
	clampV    = "setpts=" + clampExpr
	clampA    = "asetpts=" + clampExpr
	liveAudio = clampA + ",aresample=async=1:min_hard_comp=0.02:first_pts=0"
)

// Every live output gets the clamp: both video layouts, the caption input,
// AAC, and the AC-3 re-encode. URL and VOD inputs don't.
func TestBuildArgsLiveClampEveryLayout(t *testing.T) {
	d := transcode.Decision{VideoCodec: "h264", VideoEncoder: "libx264", Backend: transcode.BackendSoftware,
		Profile: transcode.Profile{Name: "original", Height: 1080, VideoKbps: 8000, AudioKbps: 160}}
	ladder := transcode.JobSpec{Stdin: nonNilStdin(), OutDir: "/tmp/out", D: d, Layout: transcode.Layout{
		Rungs:     transcode.Ladder(720),
		Audio:     []transcode.AudioTrack{{Lang: "eng", AC3: true}},
		AudioKbps: 128, Captions: true, AC3Copy: true, VideoCodec: "h264",
	}}
	one := transcode.JobSpec{Stdin: nonNilStdin(), OutDir: "/tmp/out", D: d, Layout: transcode.Layout{
		Audio: []transcode.AudioTrack{{Lang: "eng"}}, Captions: true, VideoCodec: "h264",
	}}
	for name, s := range map[string]transcode.JobSpec{"ladder": ladder, "one rung": one} {
		got := transcode.BuildArgs(s)
		if g := flagValue(got, "-filter_complex"); !strings.HasPrefix(g, "[0:v]"+clampV+",") {
			t.Errorf("%s: video graph %q does not start with the clamp", name, g)
		}
		mustContainSeq(t, got, "-data_field", "first", "-f", "lavfi", "-i",
			"movie='pipe\\:3':format_opts='probesize=20M',"+clampV+"[out0+subcc]")
		mustContainSeq(t, got, "-filter:a:0", liveAudio)
	}
	mustContainSeq(t, transcode.BuildArgs(ladder), "-c:a:1", "ac3", "-ac:a:1", "6", "-b:a:1", "384k", "-filter:a:1", liveAudio)
	url := ladder
	url.Stdin, url.InputURL, url.Layout.Captions = nil, "http://hdhr/auto/v7.1", false
	vod := url
	vod.VOD, vod.InputURL = true, "/tmp/list.txt"
	for name, s := range map[string]transcode.JobSpec{"url": url, "vod": vod} {
		if a := strings.Join(transcode.BuildArgs(s), " "); strings.Contains(a, "PREV_OUTPTS") {
			t.Errorf("%s input got the live clamp: %s", name, a)
		}
	}
}

// The live pipe is hardened; URL and VOD (concat) inputs keep their flags.
func TestBuildArgsLiveInputHardening(t *testing.T) {
	d := transcode.Decision{VideoCodec: "h264", VideoEncoder: "libx264", Backend: transcode.BackendSoftware,
		Profile: transcode.Profile{Name: "low", Height: 480, VideoKbps: 1500, AudioKbps: 96}}
	live := transcode.BuildArgs(transcode.JobSpec{Stdin: nonNilStdin(), OutDir: "/tmp/out", D: d})
	mustContainSeq(t, live, "-thread_queue_size", "1024", "-probesize", "20M",
		"-fflags", "+discardcorrupt+genpts", "-err_detect", "ignore_err", "-i", "pipe:0")
	mustContainSeq(t, live, "-c:a:0", "aac", "-ac:a:0", "2", "-b:a:0", "96k", "-filter:a:0", liveAudio)
	for _, a := range live {
		if a == "-analyzeduration" {
			t.Errorf("live input got -analyzeduration (kept at FFmpeg's default): %q", live)
		}
	}

	l := transcode.Layout{Rungs: []transcode.Rung{{Height: 480, VideoKbps: 1500}},
		Audio: []transcode.AudioTrack{{Lang: "eng", AC3: true}}, AC3Copy: true}
	ac3 := transcode.BuildArgs(transcode.JobSpec{Stdin: nonNilStdin(), OutDir: "/tmp/out", D: d, Layout: l})
	// Each audio output is encoded to the CHANNELS its master group advertises:
	// the AAC group's "2" stays stereo, the AC-3 group's "6" is pinned to 5.1
	// (a 2.0 start must not lock the whole session to stereo).
	master := transcode.MasterPlaylist(l, 0, "", false)
	if !strings.Contains(master, `GROUP-ID="aac",NAME="English",LANGUAGE="en",DEFAULT=YES,AUTOSELECT=YES,CHANNELS="2"`) ||
		!strings.Contains(master, `GROUP-ID="ac3",NAME="English",LANGUAGE="en",DEFAULT=YES,AUTOSELECT=YES,CHANNELS="6"`) {
		t.Fatalf("master advertises unexpected CHANNELS:\n%s", master)
	}
	mustContainSeq(t, ac3, "-c:a:0", "aac", "-ac:a:0", "2", "-b:a:0", "96k", "-filter:a:0", liveAudio)
	mustContainSeq(t, ac3, "-c:a:1", "ac3", "-ac:a:1", "6", "-b:a:1", "384k", "-filter:a:1", liveAudio)
	// Non-live AC-3 stays a copy (a copy keeps the broadcast's own layout).
	mustContainSeq(t, transcode.BuildArgs(transcode.JobSpec{InputURL: "http://hdhr/auto/v7.1", OutDir: "/tmp/out", D: d, Layout: l}), "-c:a:1", "copy")

	url := transcode.BuildArgs(transcode.JobSpec{InputURL: "http://hdhr/auto/v7.1", OutDir: "/tmp/out", D: d})
	vod := transcode.BuildArgs(transcode.JobSpec{InputURL: "/r/parts.txt", VOD: true, OutDir: "/tmp/out", D: d})
	for name, args := range map[string][]string{"url": url, "vod": vod} {
		for _, a := range args {
			if a == "-err_detect" || a == "-thread_queue_size" || a == "-probesize" || strings.HasPrefix(a, "aresample") {
				t.Errorf("%s input got live-only option %q", name, a)
			}
		}
	}
	mustContainSeq(t, vod, "-fflags", "+discardcorrupt+genpts", "-f", "concat", "-safe", "0", "-i", "/r/parts.txt")
}

func TestBuildArgsInbandCaptions(t *testing.T) {
	for _, c := range []struct {
		encoder string
		backend transcode.Backend
		a53     bool // -a53cc 1 pinned
	}{
		{"libx264", transcode.BackendSoftware, true},
		{"h264_nvenc", transcode.BackendNVENC, true},
		{"h264_vaapi", transcode.BackendVAAPI, false}, // -sei default includes a53_cc
	} {
		s := transcode.JobSpec{
			Stdin: nonNilStdin(), OutDir: "/tmp/out",
			D: transcode.Decision{VideoCodec: "h264", VideoEncoder: c.encoder, Backend: c.backend,
				Profile: transcode.Profile{Name: "original", Height: 720, VideoKbps: 4000, AudioKbps: 160}},
			Layout: transcode.Layout{
				Rungs: transcode.Ladder(720), Audio: []transcode.AudioTrack{{Lang: "eng"}},
				AudioKbps: 128, InbandCaptions: true, VideoCodec: "h264",
			},
		}
		got := transcode.BuildArgs(s)
		joined := strings.Join(got, " ")
		// No second input, subtitle map or WebVTT encoder: nothing that can
		// hold up the video during a caption gap.
		for _, bad := range []string{"pipe\\:3", "subcc", "1:s:0", "webvtt", "sgroup"} {
			if strings.Contains(joined, bad) {
				t.Fatalf("%s: in-band captions must not add %q:\n%q", c.encoder, bad, got)
			}
		}
		if n := strings.Count(joined, "-i "); n != 1 {
			t.Fatalf("%s: inputs=%d want 1", c.encoder, n)
		}
		if has := flagValue(got, "-a53cc"); (has == "1") != c.a53 || has == "0" {
			t.Fatalf("%s: -a53cc=%q want pinned=%v", c.encoder, has, c.a53)
		}
	}
}

// QSV with in-band captions decodes in software (mpeg2_qsv drops A/53) and,
// on FFmpeg 6.1+, uploads for vpp_qsv, which keeps A/53 there.
func TestBuildArgsQSVInbandCaptionsUpload(t *testing.T) {
	s := transcode.JobSpec{Stdin: nonNilStdin(), OutDir: "/tmp/out",
		D: transcode.Decision{VideoCodec: "h264", VideoEncoder: "h264_qsv", Backend: transcode.BackendQSV},
		Layout: transcode.Layout{Rungs: transcode.Ladder(720), VideoCodec: "h264",
			InbandCaptions: true, VPPKeepsA53: true}}
	got := transcode.BuildArgs(s)
	mustContainSeq(t, got, "-nostats", "-init_hw_device", "qsv=hw", "-filter_hw_device", "hw", "-thread_queue_size")
	for _, a := range []string{"-hwaccel", "mpeg2_qsv"} {
		if slices.Contains(got, a) {
			t.Fatalf("captions need software decode; found %q in %q", a, got)
		}
	}
	mustContainSeq(t, got, "-filter_complex",
		"[0:v]"+clampV+",format=nv12,hwupload=extra_hw_frames=64,vpp_qsv=deinterlace=2,split=3[s0][s1][s2];"+
			"[s0]vpp_qsv=w=trunc(iw*720/ih/2)*2:h=720[v0];"+
			"[s1]vpp_qsv=w=trunc(iw*480/ih/2)*2:h=480[v1];"+
			"[s2]vpp_qsv=w=trunc(iw*360/ih/2)*2:h=360[v2]")
	mustContainSeq(t, got, "-c:v", "h264_qsv")
	mustContainSeq(t, got, "-forced_idr", "1")
	mustContainSeq(t, got, "-a53cc", "1")

	s.Layout.Rungs = transcode.Ladder(480)[:1]
	mustContainSeq(t, transcode.BuildArgs(s), "-filter_complex",
		"[0:v]"+clampV+",format=nv12,hwupload=extra_hw_frames=64,vpp_qsv=deinterlace=2:w=trunc(iw*480/ih/2)*2:h=480[v0]")
}

// Before FFmpeg 6.1, vpp_qsv drops A/53 too: filter in software and hand
// h264_qsv system-memory NV12.
func TestBuildArgsQSVInbandCaptionsSoftwareFilters(t *testing.T) {
	s := transcode.JobSpec{Stdin: nonNilStdin(), OutDir: "/tmp/out",
		D:      transcode.Decision{VideoCodec: "h264", VideoEncoder: "h264_qsv", Backend: transcode.BackendQSV},
		Layout: transcode.Layout{Rungs: transcode.Ladder(480), VideoCodec: "h264", InbandCaptions: true}}
	got := transcode.BuildArgs(s)
	for _, a := range []string{"-init_hw_device", "-hwaccel", "mpeg2_qsv", "-filter_hw_device"} {
		if slices.Contains(got, a) {
			t.Fatalf("found %q in %q", a, got)
		}
	}
	mustContainSeq(t, got, "-filter_complex",
		"[0:v]"+clampV+",yadif=0:-1:0,split=2[s0][s1];"+
			"[s0]scale=-2:480,format=nv12[v0];"+
			"[s1]scale=-2:360,format=nv12[v1]")
	mustContainSeq(t, got, "-c:v", "h264_qsv")
	mustContainSeq(t, got, "-a53cc", "1")
}

// Without in-band captions (or with the WebVTT tap) QSV stays all-hardware.
func TestBuildArgsQSVWithoutInbandCaptionsStaysHardware(t *testing.T) {
	for _, l := range []transcode.Layout{
		{Rungs: transcode.Ladder(480), VideoCodec: "h264", VPPKeepsA53: true},
		{Rungs: transcode.Ladder(480), VideoCodec: "h264", InbandCaptions: true, Captions: true, VPPKeepsA53: true},
	} {
		got := transcode.BuildArgs(transcode.JobSpec{Stdin: nonNilStdin(), OutDir: "/tmp/out",
			D:      transcode.Decision{VideoCodec: "h264", VideoEncoder: "h264_qsv", Backend: transcode.BackendQSV},
			Layout: l})
		mustContainSeq(t, got, "-hwaccel", "qsv", "-hwaccel_output_format", "qsv", "-c:v", "mpeg2_qsv")
		if strings.Contains(strings.Join(got, " "), "hwupload") || containsAdjacent(got, "-a53cc", "1") {
			t.Fatalf("layout %+v changed the hardware path: %q", l, got)
		}
	}
}
