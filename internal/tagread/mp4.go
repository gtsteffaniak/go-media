package tagread

import (
	"bytes"
	"encoding/binary"
	"io"
	"unicode/utf16"

	mp4 "github.com/abema/go-mp4"
	"github.com/gtsteffaniak/go-media/internal/errs"
	"github.com/gtsteffaniak/go-media/internal/ioat"
)

// Walk only metadata containers. abema handles large sizes and boxes
// extending to EOF. Validate each box against its parent before descending.
func (m *reader) mp4(r io.ReaderAt, size int64) error {
	rs := ioat.New(r, size)
	budget := int64(maxMetadata)
	entries := 0
	var walk func(int64, int64, string) error
	walk = func(start, end int64, parent string) error {
		for pos := start; pos < end; {
			entries++
			if entries > maxEntries {
				return errs.Unsupported
			}
			if _, err := rs.Seek(pos, io.SeekStart); err != nil {
				return err
			}
			box, err := mp4.ReadBoxInfo(rs)
			if err != nil || box.Size < box.HeaderSize || box.Size > uint64(end-pos) {
				return errs.Corrupt
			}
			body := pos + int64(box.HeaderSize)
			pos += int64(box.Size)
			name := string(box.Type[:])
			switch parent {
			case "":
				if name != "moov" {
					continue
				}
			case "moov":
				if name != "udta" && name != "meta" {
					continue
				}
			case "udta":
				if name != "meta" {
					continue
				}
			case "meta":
				if name != "ilst" {
					continue
				}
			case "ilst":
				switch name {
				case "\xa9nam", "\xa9ART", "\xa9art", "\xa9alb", "\xa9day", "\xa9gen", "trkn", "\xa9lyr", "covr":
				default:
					continue
				}
			default:
				if name != "data" {
					continue
				}
				n := pos - body
				if n < 8 {
					return errs.Corrupt
				}
				if parent == "covr" && !m.withArt {
					m.HasArtwork = m.HasArtwork || n > 8
					continue
				}
				budget -= n
				if budget < 0 {
					return errs.Unsupported
				}
				data := make([]byte, n)
				if _, err := io.ReadFull(rs, data); err != nil {
					return err
				}
				if err := m.atom(parent, binary.BigEndian.Uint32(data)&0xffffff, data[8:]); err != nil {
					return err
				}
				continue
			}
			if name == "meta" {
				if pos-body < 4 {
					return errs.Corrupt
				}
				body += 4 // full box version and flags
			}
			if err := walk(body, pos, name); err != nil {
				return err
			}
		}
		return nil
	}
	return walk(0, size, "")
}

func mp4Text(class uint32, b []byte) (string, error) {
	if class != 2 {
		return string(b), nil
	}
	if len(b)%2 != 0 {
		return "", errs.Corrupt
	}
	units := make([]uint16, len(b)/2)
	for i := range units {
		units[i] = binary.BigEndian.Uint16(b[2*i:])
	}
	return string(utf16.Decode(units)), nil
}

func (m *reader) atom(name string, class uint32, b []byte) error {
	var value string
	switch name {
	case "\xa9nam", "\xa9ART", "\xa9art", "\xa9alb", "\xa9gen", "\xa9day", "\xa9lyr":
		var err error
		value, err = mp4Text(class, b)
		if err != nil {
			return err
		}
	}
	switch name {
	case "\xa9nam":
		m.Tags.Title = value
	case "\xa9ART", "\xa9art":
		m.Tags.Artist = value
	case "\xa9alb":
		m.Tags.Album = value
	case "\xa9gen":
		m.Tags.Genre = value
	case "\xa9day":
		m.Tags.Year = year(value)
	case "\xa9lyr":
		m.lyrics = value
	case "trkn":
		if len(b) < 4 {
			return errs.Corrupt
		}
		m.Tags.Track = int(binary.BigEndian.Uint16(b[2:]))
	case "covr":
		mime := "image/jpeg"
		if class == 14 || class == 0 && bytes.HasPrefix(b, []byte("\x89PNG")) {
			mime = "image/png"
		}
		m.picture(b, mime)
	}
	return nil
}
