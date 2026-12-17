// Package ffmpegtest holds helpers shared by the subtitle golden tests in
// internal/subtitle, internal/matroska and internal/isobmff. Only _test.go
// files import it, so it never reaches the library.
package ffmpegtest

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// LiveFFmpeg returns the path of the ffmpeg on PATH for tests that diff
// go-media against a live ffmpeg. It fails t when there is no ffmpeg or
// ffprobe, or when ffmpeg's first "ffmpeg -version" line differs from the
// one recorded in versionFile (testdata/subtitle-ffmpeg-version.txt,
// written by testdata/gen-subtitles.sh); the failure names the binary,
// what was found and what was expected. Subtitle output changes between
// ffmpeg releases (7.1 and 9.0 differ on WebVTT tags and on ASS events with
// non-positive durations), so only the version the goldens pin is a valid
// reference; the golden tests run regardless. Install the pinned build with
// scripts/install-ffmpeg.sh.
func LiveFFmpeg(t testing.TB, versionFile string) string {
	t.Helper()
	ff, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Fatalf("ffmpeg is required for the live ffmpeg comparison but was not found on PATH: %v (install the pinned build with scripts/install-ffmpeg.sh)", err)
	}
	if fp, err := exec.LookPath("ffprobe"); err != nil {
		t.Fatalf("ffprobe is required for the live ffmpeg comparison but was not found on PATH: %v (install the pinned build with scripts/install-ffmpeg.sh)", err)
	} else if _, err := exec.Command(fp, "-version").Output(); err != nil {
		t.Fatalf("ffprobe at %s is required for the live ffmpeg comparison but does not run: %v", fp, err)
	}
	want, err := os.ReadFile(versionFile)
	if err != nil {
		t.Fatalf("read recorded ffmpeg version: %v", err)
	}
	out, err := exec.Command(ff, "-version").Output()
	if err != nil {
		t.Fatalf("ffmpeg at %s is required for the live ffmpeg comparison but running it with -version failed: %v", ff, err)
	}
	first, _, _ := strings.Cut(string(out), "\n")
	got, w := strings.TrimSpace(first), strings.TrimSpace(string(want))
	if got != w {
		t.Fatalf("ffmpeg at %s is %q, but the live ffmpeg comparison needs the pinned %q (scripts/install-ffmpeg.sh installs it)", ff, got, w)
	}
	return ff
}

// VTTWindow derives, from the WebVTT of a whole track, what a window
// extraction must return: the cue blocks whose start lies in
// [startMs, endMs), with both times of each cue shifted by -startMs. Blocks
// before the first cue (the header) are kept as they are. It is the oracle
// the window tests compare ExtractEmbeddedSubtitleWindow with, and is written
// independently of the extraction code (it only reads text).
func VTTWindow(t testing.TB, full string, startMs, endMs int64) string {
	t.Helper()
	lines := strings.Split(full, "\n")
	var timing []int
	for i, l := range lines {
		if strings.Contains(l, " --> ") {
			timing = append(timing, i)
		}
	}
	if len(timing) == 0 {
		return "WEBVTT\n"
	}
	// The writer emits "\n" + timing + "\n" + text + "\n" for every cue, so a
	// cue is the lines from its timing line to the blank line before the next.
	var out strings.Builder
	cues := 0
	for n, ti := range timing {
		end := len(lines) - 1
		if n+1 < len(timing) {
			end = timing[n+1] - 1
		}
		from, rest, _ := strings.Cut(lines[ti], " --> ")
		to, settings, _ := strings.Cut(rest, " ")
		fromMs, toMs := parseVTTTime(t, from), parseVTTTime(t, to)
		if fromMs < startMs || fromMs >= endMs {
			continue
		}
		if cues == 0 {
			out.WriteString(strings.Join(lines[:timing[0]-1], "\n") + "\n")
		}
		cues++
		cue := append([]string{}, lines[ti:end]...)
		cue[0] = formatVTTTime(fromMs-startMs) + " --> " + formatVTTTime(toMs-startMs)
		if settings != "" {
			cue[0] += " " + settings
		}
		out.WriteString("\n" + strings.Join(cue, "\n") + "\n")
	}
	if cues == 0 {
		return "WEBVTT\n"
	}
	return out.String()
}

// VTTCueStartsMs lists the start of every cue in a WebVTT document.
func VTTCueStartsMs(t testing.TB, vtt string) []int64 {
	t.Helper()
	var out []int64
	for _, l := range strings.Split(vtt, "\n") {
		if from, _, ok := strings.Cut(l, " --> "); ok {
			out = append(out, parseVTTTime(t, from))
		}
	}
	return out
}

func parseVTTTime(t testing.TB, s string) int64 {
	t.Helper()
	var h, m, sec, ms int64
	if n, _ := fmt.Sscanf(s, "%d:%d:%d.%d", &h, &m, &sec, &ms); n == 4 {
		return ((h*60+m)*60+sec)*1000 + ms
	}
	if n, _ := fmt.Sscanf(s, "%d:%d.%d", &m, &sec, &ms); n == 3 {
		return (m*60+sec)*1000 + ms
	}
	t.Fatalf("bad WebVTT time %q", s)
	return 0
}

func formatVTTTime(ms int64) string {
	h, m, s := ms/3600000, ms/60000%60, ms/1000%60
	if h > 0 {
		return fmt.Sprintf("%02d:%02d:%02d.%03d", h, m, s, ms%1000)
	}
	return fmt.Sprintf("%02d:%02d.%03d", m, s, ms%1000)
}
