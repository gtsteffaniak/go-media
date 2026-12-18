// Package tagread supports go-media parsers.

package tagread

import (
	"bufio"
	"io"
	"strings"

	"github.com/gtsteffaniak/go-media/internal/errs"
	"github.com/gtsteffaniak/go-media/internal/format"
	"github.com/gtsteffaniak/go-media/internal/sniff"
)

// Tags is a data type used by this package.
type Tags struct {
	Title  string
	Artist string
	Album  string
	Year   int
	Genre  string
	Track  int
	Raw    map[string]string
}

// ReadTags supports media inspection.
func ReadTags(r io.ReaderAt, size int64, fmt format.ID) (Tags, error) {
	t, _, _, err := InspectTags(r, size, fmt)
	return t, err
}

// InspectTags reads normalized tags and presence flags together.
func InspectTags(r io.ReaderAt, size int64, id format.ID) (Tags, bool, bool, error) {
	a, err := Inspect(r, size, id, false)
	return a.Tags, a.HasArtwork, a.HasEmbeddedLyrics, err
}

// HasEmbeddedLyrics reports whether nonempty lyrics are present.
func HasEmbeddedLyrics(r io.ReaderAt, size int64, id format.ID) bool {
	a, _ := Inspect(r, size, id, false)
	return a.HasEmbeddedLyrics
}

// Lyrics returns trimmed embedded lyrics.
func Lyrics(r io.ReaderAt, size int64) (string, string, error) {
	id, err := sniff.Detect(r, size)
	if err != nil {
		return "", "", err
	}
	a, err := Inspect(r, size, id, false)
	if err != nil {
		return "", "", err
	}
	if !a.HasEmbeddedLyrics {
		return "", "", errs.Unsupported
	}
	return a.Tags.Raw["lyrics"], "embedded", nil
}

// HasArtwork reports whether a nonempty picture is present.
func HasArtwork(r io.ReaderAt, size int64, id format.ID) bool {
	a, _ := Inspect(r, size, id, false)
	return a.HasArtwork
}

// Artwork returns an embedded picture and MIME type.
func Artwork(r io.ReaderAt, size int64) ([]byte, string, error) {
	id, err := sniff.Detect(r, size)
	if err != nil {
		return nil, "", err
	}
	a, err := Inspect(r, size, id, true)
	if err != nil {
		return nil, "", err
	}
	if !a.HasArtwork {
		return nil, "", errs.Unsupported
	}
	return a.Artwork, a.ArtworkMIME, nil
}

// Audio is everything FileBrowser-style callers need from one container parse.
type Audio struct {
	Tags              Tags
	HasEmbeddedLyrics bool
	HasArtwork        bool
	Artwork           []byte
	ArtworkMIME       string
}

// Bound metadata work independently of media size. MP4 media boxes and
// unneeded FLAC blocks can be skipped by offset without consuming this budget.
const maxMetadata = 32 << 20
const maxEntries = 65536

type reader struct {
	Audio
	withArt bool
	lyrics  string
}

// Inspect reads the supported fields in one pass and optionally returns art.
func Inspect(r io.ReaderAt, size int64, id format.ID, withArt bool) (Audio, error) {
	if size < 0 {
		return Audio{}, errs.Corrupt
	}
	m := reader{withArt: withArt}
	var err error
	switch id {
	case format.MP3:
		err = m.id3(r, size)
	case format.FLAC:
		err = m.flac(r, size)
	case format.OGG:
		err = m.ogg(bufio.NewReader(io.NewSectionReader(r, 0, min(size, maxMetadata))))
	case format.MP4:
		err = m.mp4(r, size)
	default:
		return Audio{}, errs.Unsup("tags", string(id))
	}
	if err != nil {
		return Audio{}, err
	}
	m.Tags.Raw = map[string]string{}
	if text := strings.TrimSpace(m.lyrics); text != "" {
		m.Tags.Raw["lyrics"] = text
		m.HasEmbeddedLyrics = true
	}
	return m.Audio, nil
}

func (m *reader) picture(data []byte, mime string) {
	if len(data) == 0 {
		return
	}
	m.HasArtwork = true
	if m.withArt {
		if mime == "" {
			mime = "image/jpeg"
		}
		m.Artwork, m.ArtworkMIME = data, mime
	}
}
