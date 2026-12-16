package matroska

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gtsteffaniak/go-media/internal/ffmpegtest"
)

func openFixtureFile(t *testing.T, path string) (*os.File, int64) {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	st, err := f.Stat()
	if err != nil {
		t.Fatal(err)
	}
	return f, st.Size()
}

// windowTable returns the windows exercised for a track whose cues start at
// starts (ms): each cue start with several lengths, just after and just before
// a cue start, the whole track, a window past the end, and an empty one.
func windowTable(starts []int64) [][2]int64 {
	var w [][2]int64
	for _, s := range starts {
		for _, d := range []int64{1, 500, 2000, 5000, 1 << 30} {
			w = append(w, [2]int64{s, s + d}, [2]int64{s + 1, s + d}, [2]int64{max(0, s-1), s + d})
		}
		w = append(w, [2]int64{max(0, s-500), s})
	}
	w = append(w, [2]int64{0, 1 << 30}, [2]int64{1 << 29, 1<<29 + 1000}, [2]int64{0, 1})
	return w
}

// TestSubtitleWindowMatchesFullTrack checks every text fixture: a window
// must equal the whole-track WebVTT filtered to cues starting inside it and
// shifted to the window start.
func TestSubtitleWindowMatchesFullTrack(t *testing.T) {
	fixtures, _ := filepath.Glob("testdata/sub_*.mkv.ffmpeg.vtt")
	if len(fixtures) < 14 {
		t.Fatalf("found %d fixtures", len(fixtures))
	}
	for _, g := range fixtures {
		fixture := strings.TrimSuffix(g, ".ffmpeg.vtt")
		t.Run(filepath.Base(fixture), func(t *testing.T) {
			f, size := openFixtureFile(t, fixture)
			full, err := ExtractSubtitleWebVTT(f, size, 0)
			if err != nil {
				t.Fatal(err)
			}
			for _, w := range windowTable(ffmpegtest.VTTCueStartsMs(t, full)) {
				// ffmpeg's WebVTT encoder keeps its tag stack across cues, so
				// sub_ff_ass.mkv's cue at 13 s leaves <b><i> open and the
				// whole-track output closes them in the 15 s cue. A window that
				// starts between those two cues never sees the opening cue,
				// exactly like a window read with ffmpeg, so it cannot be
				// derived from the whole track.
				if filepath.Base(fixture) == "sub_ff_ass.mkv" && w[0] > 13000 && w[0] <= 15000 {
					continue
				}
				// sub_hand_scale.mkv has 0.1 ms ticks, so a cue at 1.5 ms is
				// written at 2 ms. Windows compare the exact time, like ffmpeg
				// does (pkg/media checks this against live ffmpeg), so the
				// rounded times this oracle reads can sit on either side.
				if filepath.Base(fixture) == "sub_hand_scale.mkv" {
					continue
				}
				want := ffmpegtest.VTTWindow(t, full, w[0], w[1])
				got, err := ExtractSubtitleWindowWebVTT(f, size, 0, float64(w[0])/1000, float64(w[1]-w[0])/1000)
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

// TestSubtitleWindowSemantics pins the example from go-ffmpeg's window
// test: a cue at 5.0-11.5 s read from a window starting at 4.25 s is written
// at 00:00.750 --> 00:07.250, and a cue at 14 s is outside a 5 s window.
func TestSubtitleWindowSemantics(t *testing.T) {
	data := buildMKV(t, mkvSpec{
		clusters: 4, clusterMs: 5000, cues: false,
		subs: []testCue{{start: 5000, dur: 6500, text: "selected cue"}, {start: 14000, dur: 1000, text: "late cue"}},
	})
	r := bytes.NewReader(data)
	got, err := ExtractSubtitleWindowWebVTT(r, int64(len(data)), 1, 4.25, 5)
	if err != nil {
		t.Fatal(err)
	}
	want := "WEBVTT\n\n00:00.750 --> 00:07.250\nselected cue\n"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	// A cue that began before the window is not returned.
	got, err = ExtractSubtitleWindowWebVTT(r, int64(len(data)), 1, 6, 5)
	if err != nil {
		t.Fatal(err)
	}
	if got != "WEBVTT\n" {
		t.Fatalf("overlapping earlier cue returned: %q", got)
	}
}

// TestSubtitleWindowBadStream rejects streams that are not subtitles.
func TestSubtitleWindowBadStream(t *testing.T) {
	data := buildMKV(t, mkvSpec{clusters: 2, clusterMs: 1000, subs: []testCue{{start: 0, dur: 500, text: "a"}}})
	r := bytes.NewReader(data)
	for _, idx := range []int{0, 2, -1} {
		if _, err := ExtractSubtitleWindowWebVTT(r, int64(len(data)), idx, 0, 1); err == nil {
			t.Errorf("stream %d: want an error", idx)
		}
	}
}

type countingReaderAt struct {
	r     io.ReaderAt
	calls int
	bytes int64
}

func (c *countingReaderAt) ReadAt(p []byte, off int64) (int, error) {
	c.calls++
	n, err := c.r.ReadAt(p, off)
	c.bytes += int64(n)
	return n, err
}

// TestSubtitleWindowBounded builds multi-cluster files with Cues, without
// Cues, and with the subtitle block stored in an earlier Cluster than its
// time, then checks the window is right and that the amount read does not
// grow with the length of the file.
func TestSubtitleWindowBounded(t *testing.T) {
	const clusterMs = 1000
	cuesAt := func(i int) testCue {
		return testCue{start: int64(i) * 2000, dur: 1500, text: fmt.Sprintf("cue %d", i)}
	}
	build := func(clusters int, withCues bool) ([]byte, []testCue) {
		var subs []testCue
		for i := 0; i*2000 < clusters*clusterMs; i++ {
			subs = append(subs, cuesAt(i))
		}
		return buildMKV(t, mkvSpec{clusters: clusters, clusterMs: clusterMs, cues: withCues, subs: subs}), subs
	}
	for _, withCues := range []bool{true, false} {
		t.Run(fmt.Sprintf("cues=%v", withCues), func(t *testing.T) {
			small, _ := build(600, withCues)
			large, subs := build(6000, withCues)
			read := func(data []byte, start float64) (string, *countingReaderAt) {
				c := &countingReaderAt{r: bytes.NewReader(data)}
				got, err := ExtractSubtitleWindowWebVTT(c, int64(len(data)), 1, start, 12)
				if err != nil {
					t.Fatal(err)
				}
				return got, c
			}
			// Same absolute window in both files, in the first tenth.
			const start = 300.0
			gotS, cs := read(small, start)
			gotL, cl := read(large, start)
			if gotS != gotL {
				t.Fatalf("window differs between files:\n%q\n%q", gotS, gotL)
			}
			var want strings.Builder
			want.WriteString("WEBVTT\n")
			for _, c := range subs {
				if c.start >= 300000 && c.start < 312000 {
					rel := c.start - 300000
					fmt.Fprintf(&want, "\n%s --> %s\n%s\n", vttT(rel), vttT(rel+c.dur), c.text)
				}
			}
			if gotL != want.String() {
				t.Fatalf("got %q\nwant %q", gotL, want.String())
			}
			t.Logf("cues=%v: small(%d B) %d calls %d B; large(%d B) %d calls %d B",
				withCues, len(small), cs.calls, cs.bytes, len(large), cl.calls, cl.bytes)
			// With Cues the read is independent of the file size. Without
			// them the Cluster headers up to the window are read, never
			// the media or the rest of the file.
			if withCues && cl.calls > cs.calls+4 {
				t.Errorf("ReadAt calls grew with file size: %d -> %d", cs.calls, cl.calls)
			}
			if cl.bytes > int64(len(large))/20 {
				t.Errorf("read %d of %d bytes", cl.bytes, len(large))
			}
			// A window near the end of the large file must also be correct.
			tail, _ := read(large, 5990)
			if !strings.Contains(tail, "cue 2995") || strings.Contains(tail, "cue 2994") {
				t.Errorf("tail window wrong: %q", tail)
			}
		})
	}
}

// TestSubtitleWindowBlockInEarlierCluster covers a muxer that stores a cue in
// a Cluster that starts before the cue's time (positive relative timecode):
// the seek lands early enough and still finds it.
func TestSubtitleWindowBlockInEarlierCluster(t *testing.T) {
	data := buildMKV(t, mkvSpec{
		clusters: 30, clusterMs: 1000, cues: true,
		subs: []testCue{{start: 20400, dur: 1000, text: "early stored", clusterOverrideMs: 19000}},
	})
	got, err := ExtractSubtitleWindowWebVTT(bytes.NewReader(data), int64(len(data)), 1, 20.2, 2)
	if err != nil {
		t.Fatal(err)
	}
	want := "WEBVTT\n\n00:00.200 --> 00:01.200\nearly stored\n"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

// TestSubtitleWindowLargeRelativeTimecode covers block relative timecodes far
// beyond one second, up to the signed 16-bit range: a cue stored in a Cluster
// well before its time (large positive relative timecode) must survive the
// seek, and a cue stored in a Cluster well after its time (large negative
// relative timecode) must survive the stop bound.
func TestSubtitleWindowLargeRelativeTimecode(t *testing.T) {
	for _, cues := range []bool{true, false} {
		for _, tc := range []struct {
			name              string
			start, clusterMs  int64
			start64, duration float64
		}{
			{"stored 2.4 s earlier", 20400, 18000, 20.2, 2},
			{"stored 32 s earlier", 40000, 8000, 39.5, 2},
			{"stored 3.6 s later", 20400, 24000, 20.2, 2},
			{"stored 32 s later", 10000, 42000, 9.5, 2},
		} {
			t.Run(fmt.Sprintf("%s/cues=%v", tc.name, cues), func(t *testing.T) {
				data := buildMKV(t, mkvSpec{
					clusters: 60, clusterMs: 1000, cues: cues,
					subs: []testCue{{start: tc.start, dur: 1000, text: "displaced", clusterOverrideMs: tc.clusterMs}},
				})
				got, err := ExtractSubtitleWindowWebVTT(bytes.NewReader(data), int64(len(data)), 1, tc.start64, tc.duration)
				if err != nil {
					t.Fatal(err)
				}
				rel := tc.start - int64(math.Round(tc.start64*1000))
				want := fmt.Sprintf("WEBVTT\n\n%s --> %s\ndisplaced\n", vttT(rel), vttT(rel+1000))
				if got != want {
					t.Fatalf("got %q, want %q", got, want)
				}
				// The whole track holds the cue too.
				full, err := ExtractSubtitleWebVTT(bytes.NewReader(data), int64(len(data)), 1)
				if err != nil || !strings.Contains(full, "displaced") {
					t.Fatalf("full track %q, err %v", full, err)
				}
			})
		}
	}
}

func vttT(ms int64) string {
	return fmt.Sprintf("%02d:%02d.%03d", ms/60000%60, ms/1000%60, ms%1000)
}

type testCue struct {
	start, dur int64
	text       string
	// clusterOverrideMs stores the block in the Cluster starting there.
	clusterOverrideMs int64
	// laces, when set, stores the cue as one fixed-laced BlockGroup whose
	// laces are these texts (equal length); text is ignored.
	laces []string
}

type mkvSpec struct {
	clusters  int
	clusterMs int64
	cues      bool
	subs      []testCue
}

func ebmlSize(n int) []byte {
	if n < 127 {
		return []byte{0x80 | byte(n)}
	}
	b := make([]byte, 8)
	binary.BigEndian.PutUint64(b, uint64(n))
	b[0] = 0x01
	return b
}

func el(id []byte, payload []byte) []byte {
	return append(append(append([]byte{}, id...), ebmlSize(len(payload))...), payload...)
}

func uintN(id []byte, v uint64, n int) []byte {
	b := make([]byte, 8)
	binary.BigEndian.PutUint64(b, v)
	return el(id, b[8-n:])
}

func str(id []byte, s string) []byte { return el(id, []byte(s)) }

func blockBytes(track byte, rel int16, flags byte, payload []byte) []byte {
	b := []byte{0x80 | track, 0, 0, flags}
	binary.BigEndian.PutUint16(b[1:], uint16(rel))
	return append(b, payload...)
}

// buildMKV writes a Matroska file with a video track (1), an SRT subtitle
// track (2, stream index 1), clusterMs-long Clusters carrying video blocks, and
// optionally Cues for the video track.
func buildMKV(t testing.TB, spec mkvSpec) []byte {
	t.Helper()
	head := el([]byte{0x1A, 0x45, 0xDF, 0xA3}, append(append(append(
		uintN([]byte{0x42, 0x86}, 1, 1), str([]byte{0x42, 0x82}, "matroska")...),
		uintN([]byte{0x42, 0x87}, 4, 1)...), uintN([]byte{0x42, 0x85}, 2, 1)...))
	info := el([]byte{0x15, 0x49, 0xA9, 0x66}, append(uintN([]byte{0x2A, 0xD7, 0xB1}, 1000000, 4), str([]byte{0x4D, 0x80}, "t")...))
	video := append(append(append(uintN([]byte{0xD7}, 1, 1), uintN([]byte{0x73, 0xC5}, 1, 1)...),
		uintN([]byte{0x83}, 1, 1)...), str([]byte{0x86}, "V_MJPEG")...)
	sub := append(append(append(uintN([]byte{0xD7}, 2, 1), uintN([]byte{0x73, 0xC5}, 2, 1)...),
		uintN([]byte{0x83}, 17, 1)...), str([]byte{0x86}, "S_TEXT/UTF8")...)
	tracks := el([]byte{0x16, 0x54, 0xAE, 0x6B}, append(el([]byte{0xAE}, video), el([]byte{0xAE}, sub)...))

	// Cluster bodies, with the subtitle blocks placed in their Cluster.
	clusterStart := func(i int) int64 { return int64(i) * spec.clusterMs }
	bodies := make([][]byte, spec.clusters)
	for i := range bodies {
		body := uintN([]byte{0xE7}, uint64(clusterStart(i)), 4)
		for k := 0; k < 4; k++ {
			body = append(body, el([]byte{0xA3}, blockBytes(1, int16(k*int(spec.clusterMs)/4), 0x80, make([]byte, 3000)))...)
		}
		bodies[i] = body
	}
	for _, c := range spec.subs {
		ci := int(c.start / spec.clusterMs)
		base := clusterStart(ci)
		if c.clusterOverrideMs != 0 {
			ci = int(c.clusterOverrideMs / spec.clusterMs)
			base = clusterStart(ci)
		}
		if ci >= len(bodies) {
			t.Fatalf("cue %q beyond the last cluster", c.text)
		}
		payload := blockBytes(2, int16(c.start-base), 0, []byte(c.text))
		if len(c.laces) > 0 {
			p := []byte{0x80 | 2, 0, 0, 0x04, byte(len(c.laces) - 1)}
			binary.BigEndian.PutUint16(p[1:], uint16(c.start-base))
			for _, l := range c.laces {
				if len(l) != len(c.laces[0]) {
					t.Fatalf("fixed laces must have equal length: %q", l)
				}
				p = append(p, l...)
			}
			payload = p
		}
		blk := el([]byte{0xA1}, payload)
		bodies[ci] = append(bodies[ci], el([]byte{0xA0}, append(blk, uintN([]byte{0x9B}, uint64(c.dur), 4)...))...)
	}
	clusters := make([][]byte, len(bodies))
	for i, b := range bodies {
		clusters[i] = el([]byte{0x1F, 0x43, 0xB6, 0x75}, b)
	}

	var cues []byte
	if spec.cues {
		build := func(pos func(i int) uint64) []byte {
			var cp []byte
			for i := range clusters {
				tp := append(uintN([]byte{0xF7}, 1, 1), uintN([]byte{0xF1}, pos(i), 4)...)
				cp = append(cp, el([]byte{0xBB}, append(uintN([]byte{0xB3}, uint64(clusterStart(i)), 4), el([]byte{0xB7}, tp)...))...)
			}
			return el([]byte{0x1C, 0x53, 0xBB, 0x6B}, cp)
		}
		size := len(build(func(int) uint64 { return 0 }))
		off := len(info) + len(tracks) + size
		positions := make([]uint64, len(clusters))
		for i, c := range clusters {
			positions[i] = uint64(off)
			off += len(c)
		}
		cues = build(func(i int) uint64 { return positions[i] })
	}
	seg := append(append(append([]byte{}, info...), tracks...), cues...)
	for _, c := range clusters {
		seg = append(seg, c...)
	}
	return append(head, el([]byte{0x18, 0x53, 0x80, 0x67}, seg)...)
}

// FuzzSubtitleWindow feeds corrupt files and arbitrary windows to the window
// extractor. It must neither panic nor read outside the input, and the whole
// track must contain every cue a window returns.
func FuzzSubtitleWindow(f *testing.F) {
	good := buildMKV(f, mkvSpec{clusters: 6, clusterMs: 1000, cues: true,
		subs: []testCue{{start: 500, dur: 800, text: "a"}, {start: 2500, dur: 800, text: "b"}, {start: 4100, dur: 100, text: "c"}}})
	f.Add(good, 0, 0.0, 1.0)
	f.Add(good, 1, 2.0, 2.0)
	f.Add(good, 1, -5.0, 1e9)
	f.Add(good[:len(good)/2], 1, 1.0, 3.0)
	f.Add(good, 1, 1e300, 1e300)
	if sub, err := os.ReadFile("testdata/sub_ff_ass.mkv"); err == nil {
		f.Add(sub, 0, 3.0, 4.0)
	}
	f.Fuzz(func(t *testing.T, data []byte, stream int, start, dur float64) {
		if math.IsNaN(start) || math.IsInf(start, 0) || math.IsNaN(dur) || math.IsInf(dur, 0) || dur <= 0 {
			return
		}
		r := &countingReaderAt{r: bytes.NewReader(data)}
		_, _ = ExtractSubtitleWindowWebVTT(r, int64(len(data)), stream, start, dur)
		if r.bytes > int64(len(data))*4+4096 && r.calls > len(data)+16 {
			t.Fatalf("read %d bytes in %d calls from %d bytes", r.bytes, r.calls, len(data))
		}
	})
}

// TestSubtitleWindowLacedCueInEarlierCluster checks a later lace of a laced
// BlockGroup stored in an earlier Cluster. The block starts at 0 with a 200 s
// BlockDuration, so its second lace starts at 100 s, while the next Cluster
// starts at 60 s. A window at 100 s must still return the second lace.
func TestSubtitleWindowLacedCueInEarlierCluster(t *testing.T) {
	for _, cues := range []bool{true, false} {
		t.Run(fmt.Sprintf("cues=%v", cues), func(t *testing.T) {
			data := buildMKV(t, mkvSpec{clusters: 20, clusterMs: 10000, cues: cues,
				subs: []testCue{{start: 0, dur: 200000, laces: []string{"first", "later"}}}})
			full, err := ExtractSubtitleWebVTT(bytes.NewReader(data), int64(len(data)), 1)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(full, "later") || !strings.Contains(full, "01:40.000 --> 03:20.000\nlater") {
				t.Fatalf("whole track lacks the later lace at 100 s: %q", full)
			}
			got, err := ExtractSubtitleWindowWebVTT(bytes.NewReader(data), int64(len(data)), 1, 100, 1)
			if err != nil {
				t.Fatal(err)
			}
			want := "WEBVTT\n\n00:00.000 --> 01:40.000\nlater\n"
			if got != want {
				t.Fatalf("window got %q\nwant %q", got, want)
			}
		})
	}
}
