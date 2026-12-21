package tagread

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"strconv"
	"strings"
	"unicode/utf16"

	"github.com/gtsteffaniak/go-media/internal/errs"
)

var errNoTags = errors.New("no tags found")

func (m *reader) id3(r io.ReaderAt, size int64) error {
	var h [10]byte
	if _, err := r.ReadAt(h[:], 0); err != nil {
		return err
	}
	if string(h[:3]) != "ID3" {
		var b [128]byte
		if size < 128 {
			return errNoTags
		}
		if _, err := r.ReadAt(b[:], size-128); err != nil {
			return err
		}
		if string(b[:3]) != "TAG" {
			return errNoTags
		}
		field := func(v []byte) string { return strings.Trim(string(v), " \x00") }
		t := &m.Tags
		t.Title, t.Artist, t.Album = field(b[3:33]), field(b[33:63]), field(b[63:93])
		t.Year, _ = strconv.Atoi(field(b[93:97]))
		if b[125] == 0 {
			t.Track = int(b[126])
		}
		if int(b[127]) < 148 {
			t.Genre = id3v2Genres[b[127]]
		}
		return nil
	}
	v := h[3]
	if v < 2 || v > 4 || v == 2 && h[5]&0x40 != 0 {
		return errs.Unsupported
	}
	n := syncSafe(h[6:])
	if n < 0 || int64(n) > size-10 {
		return errs.Corrupt
	}
	if n > maxMetadata {
		return errs.Unsupported
	}
	data := make([]byte, n)
	if _, err := r.ReadAt(data, 10); err != nil {
		return err
	}
	unsync := h[5]&0x80 != 0
	if v < 4 && unsync {
		data = deunsync(data)
	}
	if v >= 3 && h[5]&0x40 != 0 {
		if len(data) < 4 {
			return errs.Corrupt
		}
		skip := int64(binary.BigEndian.Uint32(data)) + 4
		if v == 4 {
			skip = int64(syncSafe(data[:4]))
		}
		if skip < 4 || skip > int64(len(data)) {
			return errs.Corrupt
		}
		data = data[skip:]
	}
	return m.frames(v, data, unsync)
}

func syncSafe(b []byte) int {
	n := 0
	for _, c := range b {
		if c >= 128 {
			return -1
		}
		n = n<<7 | int(c)
	}
	return n
}

// Remove inserted zeroes in place, after splitting frames for ID3v2.4.
func deunsync(b []byte) []byte {
	out := b[:0]
	for len(b) > 0 {
		c := b[0]
		out = append(out, c)
		b = b[1:]
		if c == 255 && len(b) > 0 && b[0] == 0 {
			b = b[1:]
		}
	}
	return out
}

func (m *reader) frames(v byte, b []byte, unsync bool) error {
	seen := make(map[string]bool)
	for count := 0; len(b) > 0 && b[0] != 0; count++ {
		if count >= maxEntries {
			return errs.Unsupported
		}
		var id string
		var flags byte
		var n int
		if v == 2 {
			if len(b) < 6 {
				return errs.Corrupt
			}
			id = string(b[:3])
			n = int(b[3])<<16 | int(b[4])<<8 | int(b[5])
			b = b[6:]
		} else {
			if len(b) < 10 {
				return errs.Corrupt
			}
			id = string(b[:4])
			flags = b[9]
			n = int(binary.BigEndian.Uint32(b[4:8]))
			if v == 4 {
				n = syncSafe(b[4:8])
			}
			b = b[10:]
		}
		if n < 0 || n > len(b) {
			return errs.Corrupt
		}
		p := b[:n]
		b = b[n:]
		// Compressed and encrypted frames cannot be interpreted as plain text.
		if n == 0 || seen[id] || v == 3 && flags&0xc0 != 0 || v == 4 && flags&0x0c != 0 {
			continue
		}
		if v == 4 && (unsync || flags&2 != 0) {
			p = deunsync(p)
		}
		skip := 0
		if v == 3 && flags&0x20 != 0 || v == 4 && flags&0x40 != 0 {
			skip++
		}
		if v == 4 && flags&1 != 0 {
			skip += 4
		}
		if skip >= len(p) {
			return errs.Corrupt
		}
		enc, p := p[skip], p[skip+1:]
		if (id[0] == 'T' || id == "USLT" || id == "ULT") && len(p) > 1<<20 {
			continue
		}
		switch id {
		case "TT2", "TIT2":
			m.Tags.Title = text(enc, p)
		case "TP1", "TPE1":
			m.Tags.Artist = text(enc, p)
		case "TAL", "TALB":
			m.Tags.Album = text(enc, p)
		case "TYE", "TYER", "TDRC":
			m.Tags.Year = year(text(enc, p))
		case "TRK", "TRCK":
			s, _, _ := strings.Cut(text(enc, p), "/")
			m.Tags.Track, _ = strconv.Atoi(strings.TrimSpace(s))
		case "TCO", "TCON":
			m.Tags.Genre = genre(text(enc, p))
		case "USLT", "ULT":
			if len(p) < 3 {
				return errs.Corrupt
			}
			m.lyrics = text(enc, afterDescription(enc, p[3:]))
		case "PIC", "APIC":
			var mime string
			if id == "PIC" {
				if len(p) < 4 {
					return errs.Corrupt
				}
				mime = "image/" + strings.ToLower(string(p[:3]))
				if mime == "image/jpg" {
					mime = "image/jpeg"
				}
				p = p[3:]
			} else {
				i := bytes.IndexByte(p, 0)
				if i < 0 || i+1 >= len(p) {
					return errs.Corrupt
				}
				mime = string(p[:i])
				p = p[i+1:]
			}
			m.picture(afterDescription(enc, p[1:]), mime)
		default:
			continue
		}
		seen[id] = true
	}
	return nil
}

func afterDescription(enc byte, p []byte) []byte {
	if enc == 1 || enc == 2 {
		for i := 0; i+1 < len(p); i += 2 {
			if p[i] == 0 && p[i+1] == 0 {
				return p[i+2:]
			}
		}
	} else if i := bytes.IndexByte(p, 0); i >= 0 {
		return p[i+1:]
	}
	return nil
}

func text(enc byte, b []byte) string {
	switch enc {
	case 0:
		var s strings.Builder
		for _, c := range b {
			if c == 0 {
				break
			}
			s.WriteRune(rune(c))
		}
		return s.String()
	case 1, 2:
		var order binary.ByteOrder = binary.BigEndian
		if len(b) >= 2 {
			switch binary.BigEndian.Uint16(b) {
			case 0xfffe:
				order = binary.LittleEndian
				b = b[2:]
			case 0xfeff:
				b = b[2:]
			}
		}
		units := make([]uint16, 0, len(b)/2)
		for len(b) >= 2 {
			u := order.Uint16(b)
			if u == 0 {
				break
			}
			units = append(units, u)
			b = b[2:]
		}
		return string(utf16.Decode(units))
	case 3:
		s, _, _ := bytes.Cut(b, []byte{0})
		return string(s)
	}
	return ""
}

func genre(s string) string {
	var parts []string
	// Bound expansion of repeated numeric genre references.
	for len(parts) < 256 && strings.HasPrefix(s, "(") {
		num, rest, ok := strings.Cut(s[1:], ")")
		n, err := strconv.Atoi(num)
		if !ok || err != nil || n < 0 || n >= len(id3v2Genres) {
			break
		}
		parts = append(parts, id3v2Genres[n])
		s = strings.TrimSpace(rest)
	}
	if s != "" {
		parts = append(parts, strings.ReplaceAll(s, "((", "("))
	}
	return strings.Join(parts, " ")
}

func year(s string) int {
	if len(s) < 4 {
		return 0
	}
	n, _ := strconv.Atoi(s[:4])
	return n
}
