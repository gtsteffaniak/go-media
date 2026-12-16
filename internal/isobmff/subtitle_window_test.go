package isobmff

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/gtsteffaniak/go-media/internal/errs"
	"github.com/gtsteffaniak/go-media/internal/ffmpegtest"
)

// TestSubtitleWindowMatchesFullTrack checks every tx3g and wvtt fixture: a
// window must equal the whole-track WebVTT filtered to cues starting inside it
// and shifted to the window start.
func TestSubtitleWindowMatchesFullTrack(t *testing.T) {
	fixtures, _ := filepath.Glob("testdata/sub_*.mp4")
	if len(fixtures) < 6 {
		t.Fatalf("found %d fixtures", len(fixtures))
	}
	for _, fixture := range fixtures {
		t.Run(filepath.Base(fixture), func(t *testing.T) {
			f, err := os.Open(fixture)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			st, _ := f.Stat()
			full, err := ExtractSubtitleWebVTT(f, st.Size(), 0)
			if err != nil {
				t.Fatal(err)
			}
			starts := ffmpegtest.VTTCueStartsMs(t, full)
			if len(starts) == 0 {
				t.Fatal("fixture has no cues")
			}
			var windows [][2]int64
			for _, s := range starts {
				for _, d := range []int64{1, 500, 2000, 5000, 1 << 30} {
					windows = append(windows, [2]int64{s, s + d}, [2]int64{s + 1, s + d}, [2]int64{max(0, s-1), s + d})
				}
				windows = append(windows, [2]int64{max(0, s-500), s})
			}
			windows = append(windows, [2]int64{0, 1 << 30}, [2]int64{1 << 29, 1<<29 + 1000})
			for _, w := range windows {
				want := ffmpegtest.VTTWindow(t, full, w[0], w[1])
				got, err := ExtractSubtitleWindowWebVTT(f, st.Size(), 0, float64(w[0])/1000, float64(w[1]-w[0])/1000)
				if err != nil {
					t.Fatalf("window %v: %v", w, err)
				}
				if got != want {
					t.Fatalf("window %v differs\n got: %q\nwant: %q", w, got, want)
				}
			}
		})
	}
}

// TestSubtitleWindowNotSubtitleTrack refuses a track that is not a subtitle.
func TestSubtitleWindowNotSubtitleTrack(t *testing.T) {
	f, err := os.Open("../../testdata/red.mp4")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	st, _ := f.Stat()
	_, err = ExtractSubtitleWindowWebVTT(f, st.Size(), 0, 0, 1)
	if !errors.Is(err, errs.Unsupported) {
		t.Fatalf("err = %v, want errs.Unsupported", err)
	}
}
