package media_test

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gtsteffaniak/go-media/internal/ffmpegtest"
	"github.com/gtsteffaniak/go-media/pkg/media"
)

// ffmpegWindow reproduces go-ffmpeg's ExtractSubtitleWindow: ffmpeg reads the
// file through a concat inpoint/outpoint window and writes WebVTT.
// ffmpegNoWindowReference reports whether err is ffmpeg's concat demuxer
// refusing an inpoint on path because it cannot determine the file's duration
// ("Error opening input ... Operation not permitted" while opening the
// manifest). go-ffmpeg's ExtractSubtitleWindow fails the same way on such
// files, so there is no live window reference; the window is then derived
// from ffmpeg's whole-track WebVTT instead. The fallback applies only to that
// failure and only when ffprobe reports no format duration for path; any
// other reference failure is a test failure. A missing ffprobe fails the test.
func ffmpegNoWindowReference(t *testing.T, ff, path string, err error) bool {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), "Error opening input") ||
		!strings.Contains(err.Error(), "Operation not permitted") {
		return false
	}
	probe := filepath.Join(filepath.Dir(ff), "ffprobe")
	if _, statErr := os.Stat(probe); statErr != nil {
		var lookErr error
		if probe, lookErr = exec.LookPath("ffprobe"); lookErr != nil {
			t.Fatalf("ffprobe is required to check why ffmpeg refused the window: %v", lookErr)
		}
	}
	out, probeErr := exec.Command(probe, "-v", "error", "-show_entries", "format=duration", "-of", "csv=p=0", path).Output()
	if probeErr != nil {
		t.Fatalf("ffprobe %s: %v", path, probeErr)
	}
	d := strings.TrimSpace(string(out))
	return d == "" || d == "N/A"
}

// ffmpegFullWebVTT converts the first stream of path to WebVTT with ffmpeg.
func ffmpegFullWebVTT(t *testing.T, ff, path string) (string, error) {
	t.Helper()
	var stderr bytes.Buffer
	cmd := exec.Command(ff, "-hide_banner", "-nostdin", "-v", "error", "-i", path, "-map", "0:0", "-f", "webvtt", "-")
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("ffmpeg: %v: %s", err, stderr.String())
	}
	return string(out), nil
}

func ffmpegWindow(t *testing.T, ff, path string, stream int, start, duration float64) (string, error) {
	t.Helper()
	manifest := filepath.Join(t.TempDir(), "window.ffconcat")
	body := fmt.Sprintf("ffconcat version 1.0\nfile 'file:%s'\ninpoint %.6f\noutpoint %.6f\n",
		strings.ReplaceAll(path, "'", `'\''`), start, start+duration)
	if err := os.WriteFile(manifest, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	cmd := exec.Command(ff, "-hide_banner", "-nostats", "-nostdin", "-v", "error",
		"-copyts", "-f", "concat", "-safe", "0", "-i", manifest,
		"-ss", "0", "-avoid_negative_ts", "disabled",
		"-map", fmt.Sprintf("0:%d", stream), "-c:s", "webvtt", "-f", "webvtt", "-")
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("ffmpeg: %v: %s", err, stderr.String())
	}
	return string(out), nil
}

// TestExtractEmbeddedSubtitleWindowMatchesGoFFmpeg compares the window API with
// what go-ffmpeg's ExtractSubtitleWindow command returns, on a real video with
// an SRT track (the shape go-ffmpeg tests) and on every ffmpeg-readable
// subtitle fixture, over windows that include cues starting exactly at the
// window edges and cues that began before the window.
func TestExtractEmbeddedSubtitleWindowMatchesGoFFmpeg(t *testing.T) {
	ff := ffmpegtest.LiveFFmpeg(t, "../../testdata/subtitle-ffmpeg-version.txt")
	dir := t.TempDir()
	srt := filepath.Join(dir, "captions.srt")
	if err := os.WriteFile(srt, []byte(
		"1\n00:00:05,000 --> 00:00:11,500\nselected cue\n\n"+
			"2\n00:00:09,250 --> 00:00:09,750\nsecond <i>cue</i>\n\n"+
			"3\n00:00:14,000 --> 00:00:15,000\nlate cue\n\n"+
			"4\n00:00:16,000 --> 00:00:17,000\nlast cue\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "it's a video.mkv")
	var encodeErr error
	for _, codec := range []string{"libx264", "mpeg4"} {
		cmd := exec.Command(ff, "-nostdin", "-v", "error", "-f", "lavfi", "-i", "testsrc2=s=128x72:r=10:d=18",
			"-f", "lavfi", "-i", "sine=duration=18", "-i", srt,
			"-map", "0:v", "-map", "1:a", "-map", "2:s", "-c:v", codec, "-g", "20", "-c:a", "ac3", "-c:s", "srt", path)
		if out, err := cmd.CombinedOutput(); err != nil {
			encodeErr = fmt.Errorf("%s: %v: %s", codec, err, out)
			continue
		}
		encodeErr = nil
		break
	}
	if encodeErr != nil {
		t.Fatalf("cannot build a test video with %s: %v", ff, encodeErr)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	st, _ := f.Stat()
	for _, w := range [][2]float64{
		{4, 6}, {4.25, 5}, {0, 4}, {5, 1}, {5, 0.001}, {5.001, 3}, {4, 1}, {4, 1.0001},
		{9, 1}, {9.25, 0.5}, {9.5, 3}, {11.5, 3}, {13, 1}, {14, 3}, {16, 5}, {20, 5}, {0, 30}, {2.5, 2.5},
	} {
		t.Run(fmt.Sprintf("%v+%v", w[0], w[1]), func(t *testing.T) {
			want, err := ffmpegWindow(t, ff, path, 2, w[0], w[1])
			if err != nil {
				t.Fatalf("reference failed: %v", err)
			}
			got, err := media.ExtractEmbeddedSubtitleWindow(f, st.Size(), 2, w[0], w[1])
			if err != nil {
				t.Fatal(err)
			}
			if got != want {
				t.Errorf("differs from go-ffmpeg window\n got: %q\nwant: %q", got, want)
			}
		})
	}
}

// TestExtractEmbeddedSubtitleWindowMatchesFFmpegFixtures runs the same
// comparison on the golden subtitle fixtures, which hold only a subtitle
// track.
func TestExtractEmbeddedSubtitleWindowMatchesFFmpegFixtures(t *testing.T) {
	ff := ffmpegtest.LiveFFmpeg(t, "../../testdata/subtitle-ffmpeg-version.txt")
	var fixtures []string
	for _, pat := range []string{"../../internal/matroska/testdata/sub_*.mkv.ffmpeg.vtt", "../../internal/isobmff/testdata/sub_*.mp4.ffmpeg.vtt"} {
		g, _ := filepath.Glob(pat)
		for _, v := range g {
			fixtures = append(fixtures, strings.TrimSuffix(v, ".ffmpeg.vtt"))
		}
	}
	if len(fixtures) < 19 {
		t.Fatalf("found %d fixtures", len(fixtures))
	}
	for _, fixture := range fixtures {
		// ffmpeg applies this file's edit list to the timeline (media_time
		// rebases the track), which go-media intentionally does not (see
		// extractTX3G), so its windows sit on a different clock.
		if filepath.Base(fixture) == "sub_hand_tx3g_elst.mp4" {
			continue
		}
		t.Run(filepath.Base(fixture), func(t *testing.T) {
			f, err := os.Open(fixture)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			st, _ := f.Stat()
			full, err := media.ExtractEmbeddedSubtitle(f, st.Size(), 0)
			if err != nil {
				t.Fatal(err)
			}
			for _, s := range ffmpegtest.VTTCueStartsMs(t, full) {
				for _, d := range []float64{0.5, 2, 6} {
					start := float64(s) / 1000
					want, err := ffmpegWindow(t, ff, mustAbs(t, fixture), 0, start, d)
					if ffmpegNoWindowReference(t, ff, mustAbs(t, fixture), err) {
						// ffmpeg cannot run the concat inpoint window on this file, so derive
						// the window from its own whole-track WebVTT.
						ref, rerr := ffmpegFullWebVTT(t, ff, mustAbs(t, fixture))
						if rerr != nil {
							t.Fatalf("whole-track reference failed: %v", rerr)
						}
						startMs := int64(math.Round(start * 1000))
						want = ffmpegtest.VTTWindow(t, ref, startMs, startMs+int64(math.Round(d*1000)))
					} else if err != nil {
						t.Fatalf("reference failed: %v", err)
					}
					got, err := media.ExtractEmbeddedSubtitleWindow(f, st.Size(), 0, start, d)
					if err != nil {
						t.Fatal(err)
					}
					if got != want {
						t.Errorf("window %.3f+%.1f differs from go-ffmpeg window\n got: %q\nwant: %q", start, d, got, want)
					}
				}
			}
		})
	}
}

func mustAbs(t *testing.T, p string) string {
	t.Helper()
	a, err := filepath.Abs(p)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// TestExtractEmbeddedSubtitleWindowInvalid mirrors go-ffmpeg's validation.
func TestExtractEmbeddedSubtitleWindowInvalid(t *testing.T) {
	f, size := openFixture(t, "../internal/matroska/testdata/sub_srt.mkv")
	defer f.Close()
	for _, tc := range []struct {
		name         string
		idx          int
		start, durat float64
	}{
		{"negative stream", -1, 0, 1},
		{"zero duration", 0, 0, 0},
		{"negative duration", 0, 0, -1},
		{"nan start", 0, math.NaN(), 1},
		{"inf start", 0, math.Inf(1), 1},
		{"nan duration", 0, 0, math.NaN()},
		{"inf duration", 0, 0, math.Inf(1)},
		{"overflow", 0, math.MaxFloat64, math.MaxFloat64},
	} {
		if got, err := media.ExtractEmbeddedSubtitleWindow(f, size, tc.idx, tc.start, tc.durat); err == nil {
			t.Errorf("%s: accepted, returned %q", tc.name, got)
		}
	}
}

// TestExtractEmbeddedSubtitleWindowUnsupported checks callers can fall back to
// ffmpeg: bitmap codecs and unsupported containers return ErrUnsupported.
func TestExtractEmbeddedSubtitleWindowUnsupported(t *testing.T) {
	for _, fixture := range []string{
		"../internal/matroska/testdata/sub_hand_pgs.mkv",
		"../internal/matroska/testdata/sub_hand_vobsub.mkv",
		"tone.mp3",
	} {
		t.Run(filepath.Base(fixture), func(t *testing.T) {
			f, size := openFixture(t, fixture)
			defer f.Close()
			_, err := media.ExtractEmbeddedSubtitleWindow(f, size, 0, 0, 5)
			if !errors.Is(err, media.ErrUnsupported) {
				t.Fatalf("err = %v, want ErrUnsupported", err)
			}
		})
	}
}
