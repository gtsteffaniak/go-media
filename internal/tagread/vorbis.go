package tagread

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"io"
	"strconv"
	"strings"

	"github.com/gtsteffaniak/go-media/internal/errs"
)

func (m *reader) flac(r io.ReaderAt, size int64) error {
	offset := int64(4)
	budget := int64(maxMetadata)
	for range maxEntries {
		var h [4]byte
		if size-offset < 4 {
			return errs.Corrupt
		}
		if _, err := r.ReadAt(h[:], offset); err != nil {
			return err
		}
		offset += 4
		n := int64(binary.BigEndian.Uint32(h[:]) & 0xffffff)
		if n > size-offset {
			return errs.Corrupt
		}
		kind := h[0] & 127
		if kind == 4 || kind == 6 {
			budget -= n
			if budget < 0 {
				return errs.Unsupported
			}
			b := make([]byte, n)
			if _, err := r.ReadAt(b, offset); err != nil {
				return err
			}
			if kind == 4 {
				if err := m.comments(b); err != nil {
					return err
				}
			} else if err := m.flacPicture(b); err != nil {
				return err
			}
		}
		offset += n
		if h[0]&128 != 0 {
			return nil
		}
	}
	return errs.Unsupported
}

func (m *reader) oggWithLimit(r io.ReaderAt, size, limit int64) error {
	return m.ogg(bufio.NewReader(&oggScanReader{r: r, size: size, limit: limit}))
}

// oggScanReader reports a distinct error only when the parser needs more data
// after exhausting its scan budget and the underlying file continues.
type oggScanReader struct {
	r     io.ReaderAt
	size  int64
	limit int64
	off   int64
}

func (s *oggScanReader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	end := min(s.size, s.limit)
	if s.off >= end {
		if s.size <= s.limit {
			return 0, io.EOF
		}
		var next [1]byte
		n, err := s.r.ReadAt(next[:], s.off)
		if err != nil && err != io.EOF {
			return 0, err
		}
		if n > 0 {
			return 0, errs.Unsupported
		}
		if err != nil {
			return 0, err
		}
		return 0, io.ErrNoProgress
	}
	if remaining := end - s.off; int64(len(p)) > remaining {
		p = p[:remaining]
	}
	n, err := s.r.ReadAt(p, s.off)
	s.off += int64(n)
	// A full read ending at the budget may also report EOF. Let the next
	// read determine whether the underlying file continues beyond it.
	if err == io.EOF && n == len(p) && s.off == s.limit && s.size > s.limit {
		err = nil
	}
	return n, err
}

// Ogg lacing values of 255 continue a packet, possibly on the next page.
// Only collect the identification and comment packets of an audio stream.
func (m *reader) ogg(r io.Reader) error {
	var packet []byte
	var serial uint32
	var selected, identified bool
	for range maxEntries {
		var h [27]byte
		if _, err := io.ReadFull(r, h[:]); err != nil {
			return err
		}
		if string(h[:4]) != "OggS" || h[4] != 0 {
			return errs.Corrupt
		}
		var table [255]byte
		laces := table[:h[26]]
		if _, err := io.ReadFull(r, laces); err != nil {
			return err
		}
		id := binary.LittleEndian.Uint32(h[14:18])
		if !selected && h[5]&2 != 0 {
			selected = true
			serial = id
		}
		for _, n := range laces {
			if !selected || serial != id {
				if _, err := io.CopyN(io.Discard, r, int64(n)); err != nil {
					return err
				}
				continue
			}
			start := len(packet)
			packet = append(packet, make([]byte, int(n))...)
			if _, err := io.ReadFull(r, packet[start:]); err != nil {
				return err
			}
			if n == 255 {
				continue
			}
			if !identified {
				identified = bytes.HasPrefix(packet, []byte("OpusHead")) || bytes.HasPrefix(packet, []byte("\x01vorbis"))
				selected = identified
				packet = packet[:0]
				continue
			}
			for _, prefix := range []string{"OpusTags", "\x03vorbis"} {
				if bytes.HasPrefix(packet, []byte(prefix)) {
					return m.comments(packet[len(prefix):])
				}
			}
			return errs.Unsupported
		}
	}
	return errs.Unsupported
}

// field extracts a length-prefixed slice without allocating from an unchecked length.
func field(b *[]byte, order binary.ByteOrder) ([]byte, bool) {
	if len(*b) < 4 {
		return nil, false
	}
	n := order.Uint32(*b)
	rest := (*b)[4:]
	if uint64(n) > uint64(len(rest)) {
		return nil, false
	}
	*b = rest[n:]
	return rest[:n], true
}

func (m *reader) comments(b []byte) error {
	if _, ok := field(&b, binary.LittleEndian); !ok || len(b) < 4 {
		return errs.Corrupt
	}
	count := binary.LittleEndian.Uint32(b)
	b = b[4:]
	if count > maxEntries {
		return errs.Unsupported
	}
	var date, fallback string
	for range count {
		entry, ok := field(&b, binary.LittleEndian)
		if !ok {
			return errs.Corrupt
		}
		k, v, ok := bytes.Cut(entry, []byte("="))
		if !ok {
			return errs.Corrupt
		}
		if len(k) > 32 {
			continue
		}
		switch strings.ToLower(string(k)) {
		case "title":
			m.Tags.Title = string(v)
		case "artist":
			m.Tags.Artist = string(v)
		case "album":
			m.Tags.Album = string(v)
		case "genre":
			m.Tags.Genre = string(v)
		case "tracknumber":
			m.Tags.Track, _ = strconv.Atoi(string(v))
		case "lyrics":
			m.lyrics = string(v)
		case "date":
			date = string(v)
		case "year":
			fallback = string(v)
		case "metadata_block_picture":
			raw := make([]byte, base64.StdEncoding.DecodedLen(len(v)))
			n, err := base64.StdEncoding.Decode(raw, v)
			if err != nil {
				return errs.Corrupt
			}
			if err := m.flacPicture(raw[:n]); err != nil {
				return err
			}
		}
	}
	if date == "" {
		date = fallback
	}
	m.Tags.Year = year(date)
	return nil
}

func (m *reader) flacPicture(b []byte) error {
	if len(b) < 4 {
		return errs.Corrupt
	}
	b = b[4:] // picture type
	mime, ok := field(&b, binary.BigEndian)
	if !ok {
		return errs.Corrupt
	}
	if _, ok := field(&b, binary.BigEndian); !ok || len(b) < 16 {
		return errs.Corrupt
	}
	b = b[16:] // dimensions, depth and palette
	data, ok := field(&b, binary.BigEndian)
	if !ok {
		return errs.Corrupt
	}
	m.picture(data, string(mime))
	return nil
}
