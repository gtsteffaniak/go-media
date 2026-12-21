package tagread

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"strings"
	"testing"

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
