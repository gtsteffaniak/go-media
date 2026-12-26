package tagread

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/gtsteffaniak/go-media/internal/errs"
	"github.com/gtsteffaniak/go-media/internal/format"
)

func inspect(t *testing.T, id format.ID, b []byte, art bool) Audio {
	t.Helper()
	a, err := Inspect(bytes.NewReader(b), int64(len(b)), id, art)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestID3v1(t *testing.T) {
	b := make([]byte, 128)
	copy(b, "TAGTitle")
	copy(b[93:], "1999")
	b[126], b[127] = 3, 8
	a := inspect(t, format.MP3, b, false)
	if a.Tags.Title != "Title" || a.Tags.Year != 1999 || a.Tags.Track != 3 || a.Tags.Genre != "Jazz" || a.Tags.Raw == nil {
		t.Fatalf("%+v", a)
	}
}

func TestID3Frames(t *testing.T) {
	for _, v := range []byte{2, 3, 4} {
		var body []byte
		frame := func(short, long, data string) {
			if v == 2 {
				body = append(body, short...)
				body = append(body, 0, 0, byte(len(data)))
			} else {
				body = append(body, long...)
				body = append(body, 0, 0, 0, byte(len(data)), 0, 0)
			}
			body = append(body, data...)
		}
		frame("TT2", "TIT2", "\x01\xff\xfeA\x00")
		frame("TP1", "TPE1", "\x00Caf\xe9")
		frame("TRK", "TRCK", "\x03 3 / 12")
		frame("ULT", "USLT", "\x03eng\x00 song ")
		frame("PIC", "APIC", map[bool]string{true: "\x00PNG\x03\x00art", false: "\x00image/png\x00\x03\x00art"}[v == 2])
		b := append([]byte{'I', 'D', '3', v, 0, 0, 0, 0, 0, byte(len(body))}, body...)
		a := inspect(t, format.MP3, b, true)
		if a.Tags.Title != "A" || a.Tags.Artist != "Café" || a.Tags.Track != 3 {
			t.Fatalf("v2.%d: %+v", v, a)
		}
		checkArt(t, format.MP3, b)
	}
}

func checkArt(t *testing.T, id format.ID, b []byte) {
	t.Helper()
	for _, want := range []bool{false, true} {
		a := inspect(t, id, b, want)
		if !a.HasArtwork || !a.HasEmbeddedLyrics || a.Tags.Raw["lyrics"] != "song" {
			t.Fatalf("%+v", a)
		}
		if want && (string(a.Artwork) != "art" || a.ArtworkMIME != "image/png") || !want && (a.Artwork != nil || a.ArtworkMIME != "") {
			t.Fatalf("art=%v: %+v", want, a)
		}
	}
}

func TestFLACAndContinuedOggComments(t *testing.T) {
	picture := append([]byte{0, 0, 0, 3, 0, 0, 0, 9}, "image/png"...)
	picture = append(picture, make([]byte, 20)...)
	picture = append(picture, 0, 0, 0, 3, 'a', 'r', 't')
	comments := func(entries ...string) []byte {
		b := binary.LittleEndian.AppendUint32(make([]byte, 4), uint32(len(entries)))
		for _, s := range entries {
			b = binary.LittleEndian.AppendUint32(b, uint32(len(s)))
			b = append(b, s...)
		}
		return b
	}
	c := comments("LYRICS= song ")
	flac := append([]byte("fLaC"), 4, 0, 0, byte(len(c)))
	flac = append(flac, c...)
	flac = append(flac, 0x86, 0, 0, byte(len(picture)))
	checkArt(t, format.FLAC, append(flac, picture...))
	page := func(flags byte, data []byte) []byte {
		h := make([]byte, 28)
		copy(h, "OggS")
		h[5] = flags
		h[26] = 1
		h[27] = byte(len(data))
		return append(h, data...)
	}
	c = comments("TITLE="+strings.Repeat("a", 220), "lyrics=song", "METADATA_BLOCK_PICTURE="+base64.StdEncoding.EncodeToString(picture))
	for head, prefix := range map[string]string{"OpusHead": "OpusTags", "\x01vorbis": "\x03vorbis"} {
		p := append([]byte(prefix), c...)
		ogg := append(page(2, []byte(head)), page(0, p[:255])...)
		checkArt(t, format.OGG, append(ogg, page(1, p[255:])...))
	}
}

func TestMP4TagsAfterMedia(t *testing.T) {
	box := func(id string, p []byte) []byte {
		h := binary.BigEndian.AppendUint32(nil, uint32(len(p)+8))
		return append(append(h, id...), p...)
	}
	item := func(id string, kind byte, s string) []byte {
		return box(id, box("data", append([]byte{0, 0, 0, kind, 0, 0, 0, 0}, s...)))
	}
	fields := append(item("\xa9lyr", 1, " song "), item("covr", 14, "art")...)
	fields = append(fields, item("trkn", 0, "\x00\x00\x00\x07\x00\x09")...)
	meta := box("meta", append(make([]byte, 4), box("ilst", fields)...))
	b := append(box("mdat", make([]byte, 40000)), box("moov", box("udta", meta))...)
	checkArt(t, format.MP4, b)
	if inspect(t, format.MP4, b, false).Tags.Track != 7 {
		t.Fatal("track")
	}
}

func TestMalformedSizes(t *testing.T) {
	for id, b := range map[format.ID][]byte{
		format.MP3:  []byte("ID3\x04\x00\x00\x7f\x7f\x7f\x7f"),
		format.FLAC: []byte("fLaC\x86\xff\xff\xff"),
		format.MP4:  []byte("\x00\x00\x00\x07moov"),
	} {
		_, err := Inspect(bytes.NewReader(b), int64(len(b)), id, true)
		if !errors.Is(err, errs.Corrupt) {
			t.Fatalf("%s: %v", id, err)
		}
	}
}

func FuzzInspect(f *testing.F) {
	for _, s := range []string{"ID3\x04\x00\x00\x00\x00\x00\x00", "fLaC\x84\x00\x00\x00", "OggS", "\x00\x00\x00\x08moov"} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		for _, id := range []format.ID{format.MP3, format.FLAC, format.OGG, format.MP4} {
			_, _ = Inspect(bytes.NewReader(b), int64(len(b)), id, true)
		}
	})
}

func TestID3Unsynchronisation(t *testing.T) {
	// In v2.3 the frame size excludes the inserted zero, in v2.4 it includes it.
	for _, v := range []byte{3, 4} {
		b := []byte{'I', 'D', '3', v, 0, 0x80, 0, 0, 0, 14, 'T', 'I', 'T', '2', 0, 0, 0, v, 0, 0, 0, 0xff, 0, 0xe1}
		if got := inspect(t, format.MP3, b, false).Tags.Title; got != "ÿá" {
			t.Fatalf("v2.%d: %q", v, got)
		}
	}
}

func TestID3Budget(t *testing.T) {
	b := []byte{'I', 'D', '3', 4, 0, 0, 0x10, 0, 0, 1}
	_, err := Inspect(bytes.NewReader(b), maxMetadata+11, format.MP3, false)
	if !errors.Is(err, errs.Unsupported) {
		t.Fatal(err)
	}
}

func TestMP4TextEncodings(t *testing.T) {
	box := func(id string, p []byte) []byte {
		h := binary.BigEndian.AppendUint32(nil, uint32(len(p)+8))
		return append(append(h, id...), p...)
	}
	file := func(id string, class byte, p []byte) []byte {
		data := box("data", append([]byte{0, 0, 0, class, 0, 0, 0, 0}, p...))
		meta := box("meta", append(make([]byte, 4), box("ilst", box(id, data))...))
		return box("moov", box("udta", meta))
	}
	utf16BE := func(s string) []byte {
		var b []byte
		for _, u := range utf16.Encode([]rune(s)) {
			b = binary.BigEndian.AppendUint16(b, u)
		}
		return b
	}
	for _, id := range []string{"\xa9nam", "\xa9ART", "\xa9art", "\xa9alb", "\xa9gen", "\xa9day", "\xa9lyr"} {
		for _, class := range []byte{0, 1, 2} {
			t.Run(fmt.Sprintf("%q/class%d", id, class), func(t *testing.T) {
				want := "Café 日本語 🎵"
				if id == "\xa9day" {
					want = "2024-05-06"
				}
				payload := []byte(want)
				if class == 2 {
					payload = utf16BE(want)
				}
				a := inspect(t, format.MP4, file(id, class, payload), true)
				var got string
				switch id {
				case "\xa9nam":
					got = a.Tags.Title
				case "\xa9ART", "\xa9art":
					got = a.Tags.Artist
				case "\xa9alb":
					got = a.Tags.Album
				case "\xa9gen":
					got = a.Tags.Genre
				case "\xa9day":
					if a.Tags.Year != 2024 {
						t.Fatalf("year = %d, want 2024", a.Tags.Year)
					}
					return
				case "\xa9lyr":
					got = a.Tags.Raw["lyrics"]
					if !a.HasEmbeddedLyrics {
						t.Fatal("missing embedded lyrics")
					}
				}
				if got != want {
					t.Fatalf("got %q, want %q", got, want)
				}
			})
		}
		t.Run(fmt.Sprintf("%q/odd", id), func(t *testing.T) {
			b := file(id, 2, []byte{0, '2', 0})
			_, err := Inspect(bytes.NewReader(b), int64(len(b)), format.MP4, true)
			if !errors.Is(err, errs.Corrupt) {
				t.Fatalf("err = %v, want corrupt", err)
			}
		})
	}

	// Binary atoms do not depend on the text encoding.
	m := reader{withArt: true}
	if err := m.atom("trkn", 2, []byte{0, 0, 0, 7}); err != nil || m.Tags.Track != 7 {
		t.Fatalf("track = %d, err = %v", m.Tags.Track, err)
	}
	if err := m.atom("covr", 2, []byte{1, 2, 3}); err != nil || !bytes.Equal(m.Artwork, []byte{1, 2, 3}) {
		t.Fatalf("artwork = %v, err = %v", m.Artwork, err)
	}
}

func oggTestPage(flags byte, serial uint32, segments ...[]byte) []byte {
	h := make([]byte, 27)
	copy(h, "OggS")
	h[5] = flags
	binary.LittleEndian.PutUint32(h[14:18], serial)
	h[26] = byte(len(segments))
	for _, segment := range segments {
		h = append(h, byte(len(segment)))
	}
	for _, segment := range segments {
		h = append(h, segment...)
	}
	return h
}

func oggBudgetFixture() []byte {
	b := oggTestPage(2, 1, []byte("OpusHead"))
	b = append(b, oggTestPage(0, 2, []byte("other"), []byte("stream"))...)
	comment := append([]byte("OpusTags"), 0, 0, 0, 0, 1, 0, 0, 0)
	entry := "TITLE=" + strings.Repeat("a", 255)
	comment = binary.LittleEndian.AppendUint32(comment, uint32(len(entry)))
	comment = append(comment, entry...)
	return append(b, oggTestPage(0, 1, comment[:255], comment[255:])...)
}

func TestOggScanBudget(t *testing.T) {
	b := oggBudgetFixture()
	// Walk the fixture independently to identify the start of each read.
	starts := map[int]bool{}
	skipped := map[int]bool{}
	for pos := 0; pos < len(b); {
		starts[pos] = true
		count := int(b[pos+26])
		serial := binary.LittleEndian.Uint32(b[pos+14 : pos+18])
		pos += 27
		starts[pos] = true
		laces := b[pos : pos+count]
		pos += count
		for _, n := range laces {
			starts[pos] = true
			for i := 0; i < int(n); i++ {
				if serial == 2 {
					skipped[pos+i] = true
				}
			}
			pos += int(n)
		}
	}
	for cut := 0; cut < len(b); cut++ {
		t.Run(fmt.Sprint(cut), func(t *testing.T) {
			m := reader{}
			err := m.oggWithLimit(bytes.NewReader(b), int64(len(b)), int64(cut))
			if !errors.Is(err, errs.Unsupported) {
				t.Fatalf("budget %d: err = %v, want unsupported", cut, err)
			}

			want := io.ErrUnexpectedEOF
			if starts[cut] || skipped[cut] {
				want = io.EOF // io.CopyN reports EOF even for a partial skipped segment.
			}
			truncated := b[:cut]
			_, err = Inspect(bytes.NewReader(truncated), int64(cut), format.OGG, false)
			if !errors.Is(err, want) {
				t.Fatalf("truncated at %d: err = %v, want %v", cut, err, want)
			}

			m = reader{}
			err = m.oggWithLimit(bytes.NewReader(truncated), int64(cut), int64(cut))
			if !errors.Is(err, want) {
				t.Fatalf("truncated at budget %d: err = %v, want %v", cut, err, want)
			}

			// The declared size can exceed the bytes the reader actually provides.
			m = reader{}
			err = m.oggWithLimit(bytes.NewReader(truncated), int64(len(b)), int64(cut))
			if !errors.Is(err, want) {
				t.Fatalf("short reader at budget %d: err = %v, want %v", cut, err, want)
			}
			m = reader{}
			err = m.oggWithLimit(bytes.NewReader(truncated), int64(len(b)), int64(len(b)))
			if !errors.Is(err, want) {
				t.Fatalf("short reader before budget %d: err = %v, want %v", cut, err, want)
			}
		})
	}

	withAudio := append(append([]byte(nil), b...), []byte("audio")...)
	for _, limit := range []int64{int64(len(b)), int64(len(withAudio))} {
		m := reader{}
		if err := m.oggWithLimit(bytes.NewReader(withAudio), int64(len(withAudio)), limit); err != nil || m.Tags.Title != strings.Repeat("a", 255) {
			t.Fatalf("limit %d: title = %q, err = %v", limit, m.Tags.Title, err)
		}
	}
}

type oggFaultReader struct {
	data    []byte
	offset  int64
	err     error
	partial bool
}

func (r oggFaultReader) ReadAt(p []byte, off int64) (int, error) {
	if off >= r.offset {
		return 0, r.err
	}
	if r.partial && off+int64(len(p)) >= r.offset {
		n := copy(p, r.data[off:r.offset])
		return n, r.err
	}
	if off+int64(len(p)) > r.offset {
		p = p[:r.offset-off]
	}
	return bytes.NewReader(r.data).ReadAt(p, off)
}

func TestOggScanIOErrors(t *testing.T) {
	b := oggBudgetFixture()
	failure := errors.New("read failure")
	for offset := 0; offset < len(b); offset++ {
		for _, partial := range []bool{false, true} {
			r := oggFaultReader{data: b, offset: int64(offset), err: failure, partial: partial}
			m := reader{}
			if err := m.oggWithLimit(r, int64(len(b)), int64(len(b)-1)); !errors.Is(err, failure) {
				t.Fatalf("offset %d, partial %v: err = %v, want %v", offset, partial, err, failure)
			}
		}
	}
	r := oggFaultReader{data: b, offset: 10, err: failure}
	m := reader{}
	if err := m.oggWithLimit(r, int64(len(b)), 10); !errors.Is(err, failure) {
		t.Fatalf("error beyond budget: err = %v, want %v", err, failure)
	}
}

// repeatingOggReader serves an identification page followed by pages from
// another stream, without allocating the full scan budget.
type repeatingOggReader struct {
	first []byte
	page  []byte
}

func (r repeatingOggReader) ReadAt(p []byte, off int64) (int, error) {
	n := 0
	for n < len(p) {
		var src []byte
		if off < int64(len(r.first)) {
			src = r.first[off:]
		} else {
			src = r.page[(off-int64(len(r.first)))%int64(len(r.page)):]
		}
		c := copy(p[n:], src)
		n += c
		off += int64(c)
	}
	return n, nil
}

func TestOggInspectDefaultBudget(t *testing.T) {
	segment := make([]byte, 255)
	segments := make([][]byte, 255)
	for i := range segments {
		segments[i] = segment
	}
	r := repeatingOggReader{
		first: oggTestPage(2, 1, []byte("OpusHead")),
		page:  oggTestPage(0, 2, segments...),
	}
	if _, err := Inspect(r, maxMetadata+1, format.OGG, false); !errors.Is(err, errs.Unsupported) {
		t.Fatalf("err = %v, want unsupported", err)
	}
	_, err := Inspect(r, maxMetadata, format.OGG, false)
	if !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("file ending at budget: err = %v, want EOF", err)
	}
}
