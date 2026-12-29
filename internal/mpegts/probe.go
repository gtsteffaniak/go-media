package ts

import (
	"bytes"
	"fmt"
	"io"

	"github.com/gtsteffaniak/go-media/internal/errs"
	"github.com/gtsteffaniak/go-media/internal/ioat"
	"github.com/gtsteffaniak/go-media/internal/mpeg2video/bitreader"
)

const (
	packetSize = 188
	m2tsPrefix = 4
	m2tsStride = packetSize + m2tsPrefix
	maxProbe   = 8192 // packets for PAT/PMT discovery

	// ptsProbeWindow bounds how many bytes are sampled from each end of the
	// file when estimating duration from video PTS. MPEG-TS has no global
	// duration header; scanning to EOF is unbounded for multi-GB files and
	// prohibitive over ranged/remote io.ReaderAt implementations.
	ptsProbeWindow = 2 << 20 // bytes from each end
	// scanChunkBytes bounds each ReadAt when walking packets sequentially.
	// Aligned chunk reads keep large files cheap on local disk and make remote
	// ReaderAt implementations issue tens of range reads instead of one per
	// 188-byte packet.
	scanChunkBytes = 64 << 10
)

// Layout reports how TS packets are stored in the file.
type Layout struct {
	M2TS   bool
	Stride int
	Offset int
}

// DetectLayout picks plain TS (188-byte 0x47 packets) or Blu-ray M2TS (192-byte records).
func DetectLayout(r io.ReaderAt, size int64) (Layout, bool) {
	if size < int64(packetSize) {
		return Layout{}, false
	}
	buf := make([]byte, min64(size, m2tsStride*4))
	n, _ := ioat.ReadRange(r, size, 0, buf)
	buf = buf[:n]
	if len(buf) >= packetSize && buf[0] == SyncByte {
		ok := true
		for off := packetSize; off+1 <= len(buf); off += packetSize {
			if buf[off] != SyncByte {
				ok = false
				break
			}
		}
		if ok {
			return Layout{Stride: packetSize, Offset: 0}, true
		}
	}
	if len(buf) >= m2tsStride && buf[m2tsPrefix] == SyncByte {
		ok := true
		for off := m2tsStride; off+m2tsPrefix+1 <= len(buf); off += m2tsStride {
			if buf[off+m2tsPrefix] != SyncByte {
				ok = false
				break
			}
		}
		if ok {
			return Layout{M2TS: true, Stride: m2tsStride, Offset: m2tsPrefix}, true
		}
	}
	return Layout{}, false
}

func min64(a, b int64) int64 {
	if a < b {
		return a
	}
	return b
}

// Stream describes one elementary stream from the PMT.
type Stream struct {
	PID        uint16
	StreamType byte
	Codec      string
}

// Meta holds PSI and coarse duration from a bounded packet scan.
type Meta struct {
	Layout   Layout
	Streams  []Stream
	Duration float64
	VideoPID uint16
	VideoTyp byte
}

// VideoES concatenates PES payloads for the primary video PID (Annex B for H.264).
func VideoES(r io.ReaderAt, size int64, meta *Meta) ([]byte, error) {
	return concatVideoES(r, size, meta)
}

// Probe parses PAT/PMT and estimates duration from video PTS sampled at the
// head and tail of the file.
func Probe(r io.ReaderAt, size int64) (*Meta, error) {
	lay, ok := DetectLayout(r, size)
	if !ok {
		return nil, errs.NotMedia
	}
	m := &Meta{Layout: lay}
	var pmtPID uint16
	var videoPID uint16
	var videoType byte

	br := bitreader.NewReader(nil)
	p := &Packet{}
	lookupEnd := min64(size, int64(maxProbe)*int64(lay.Stride))
	scanPacketRange(r, size, lay, 0, lookupEnd, func(pkt []byte) bool {
		if pkt[0] != SyncByte {
			return true
		}
		br = bitreader.NewReader(bytes.NewReader(pkt))
		if err := p.Next(br); err != nil {
			return true
		}
		if p.PID == 0 && p.PayloadUnitStartIndicator {
			for _, e := range parsePAT(p.Payload) {
				if e.programNumber != 0 {
					pmtPID = e.pmtPID
					break
				}
			}
		}
		if pmtPID != 0 && p.PID == uint32(pmtPID) && p.PayloadUnitStartIndicator && len(m.Streams) == 0 {
			m.Streams = parsePMT(p.Payload)
			for _, s := range m.Streams {
				if s.Codec == "h264" || s.Codec == "mpeg2video" {
					videoPID = s.PID
					videoType = s.StreamType
					break
				}
			}
		}
		// PAT and PMT are enough to describe the program; stop reading early.
		return len(m.Streams) == 0
	})
	if len(m.Streams) == 0 {
		return nil, errs.Unsup("probe", "mpegts: no program map in bounded scan")
	}
	m.VideoPID = videoPID
	m.VideoTyp = videoType
	if videoPID != 0 {
		if minPTS, maxPTS, ok := scanVideoPTSRange(r, size, lay, videoPID); ok {
			m.Duration = float64(maxPTS-minPTS) / 90000.0
		}
	}
	return m, nil
}

// scanPacketRange reads whole TS packets from [start, end) in stride-aligned
// chunks and invokes fn for each packet's 188-byte payload (after any M2TS
// prefix). fn returns false to stop early. Truncated/invalid reads end the scan
// like the previous per-packet loop did.
func scanPacketRange(r io.ReaderAt, size int64, lay Layout, start, end int64, fn func(pkt []byte) bool) {
	stride := int64(lay.Stride)
	if stride <= 0 {
		return
	}
	if start < 0 {
		start = 0
	}
	if end > size {
		end = size
	}
	start -= start % stride
	chunkBytes := int64(scanChunkBytes) / stride * stride
	if chunkBytes <= 0 {
		chunkBytes = stride
	}
	buf := make([]byte, chunkBytes)
	for base := start; base < end; base += chunkBytes {
		want := chunkBytes
		if base+want > end {
			want = end - base
		}
		want -= want % stride
		if want <= 0 {
			break
		}
		n, _ := ioat.ReadRange(r, size, base, buf[:want])
		if n < lay.Stride {
			break
		}
		usable := n - n%lay.Stride
		for off := 0; off+lay.Stride <= usable; off += lay.Stride {
			pkt := buf[off+lay.Offset : off+lay.Offset+packetSize]
			if !fn(pkt) {
				return
			}
		}
		if n < int(want) {
			break
		}
	}
}

func scanVideoPTSRange(r io.ReaderAt, size int64, lay Layout, videoPID uint16) (minPTS, maxPTS uint64, ok bool) {
	scan := func(start, end int64) (windowMin, windowMax uint64, found bool) {
		br := bitreader.NewReader(nil)
		p := &Packet{}
		scanPacketRange(r, size, lay, start, end, func(pkt []byte) bool {
			if pkt[0] != SyncByte {
				return true
			}
			br = bitreader.NewReader(bytes.NewReader(pkt))
			if err := p.Next(br); err != nil {
				return true
			}
			if uint16(p.PID) != videoPID || !p.PayloadUnitStartIndicator {
				return true
			}
			if pts, ok2 := peekPESPTS(p.Payload); ok2 {
				if !found || pts < windowMin {
					windowMin = pts
				}
				if !found || pts >= windowMax {
					windowMax = pts
				}
				found = true
			}
			return true
		})
		return windowMin, windowMax, found
	}

	window := int64(ptsProbeWindow)
	if size <= 2*window {
		return scan(0, size)
	}
	// A duration needs timestamps from both ends: head-only PTS would report
	// only the tiny span covered by the first window as the whole duration.
	// If either bounded end has no video PTS, report unknown instead of a
	// silently wrong duration.
	headMin, headMax, headOK := scan(0, window)
	tailStart := (size - window) / int64(lay.Stride) * int64(lay.Stride)
	if tailStart < window {
		tailStart = window
	}
	tailMin, tailMax, tailOK := scan(tailStart, size)
	if !headOK || !tailOK {
		return 0, 0, false
	}
	minPTS, maxPTS = headMin, headMax
	if tailMin < minPTS {
		minPTS = tailMin
	}
	if tailMax > maxPTS {
		maxPTS = tailMax
	}
	return minPTS, maxPTS, true
}

type program struct {
	programNumber uint16
	pmtPID        uint16
}

func parsePAT(payload []byte) []program {
	if len(payload) < 8 || payload[0] != 0 {
		return nil
	}
	p := payload[1:]
	secLen := int(p[1]&0x0f)<<8 | int(p[2])
	if secLen+3 > len(p) {
		return nil
	}
	body := p[8 : len(p)-4]
	var out []program
	for i := 0; i+4 <= len(body); i += 4 {
		pn := uint16(body[i])<<8 | uint16(body[i+1])
		pid := uint16(body[i+2]&0x1f)<<8 | uint16(body[i+3])
		out = append(out, program{programNumber: pn, pmtPID: pid})
	}
	return out
}

func parsePMT(payload []byte) []Stream {
	if len(payload) < 12 || payload[0] != 0 {
		return nil
	}
	p := payload[1:]
	secLen := int(p[1]&0x0f)<<8 | int(p[2])
	if secLen+3 > len(p) {
		return nil
	}
	progInfoLen := int(p[10]&0x0f)<<8 | int(p[11])
	off := 12 + progInfoLen
	end := len(p) - 4
	var streams []Stream
	for off+5 <= end && off+5 <= len(p) {
		st := p[off]
		pid := uint16(p[off+1]&0x1f)<<8 | uint16(p[off+2])
		esInfoLen := int(p[off+3]&0x0f)<<8 | int(p[off+4])
		codec := streamTypeName(st)
		if len(codec) >= 2 && codec[0] == '0' && codec[1] == 'x' {
			off += 5 + esInfoLen
			continue
		}
		streams = append(streams, Stream{PID: pid, StreamType: st, Codec: codec})
		off += 5 + esInfoLen
	}
	return streams
}

func streamTypeName(st byte) string {
	switch st {
	case 0x01:
		return "mpeg1video"
	case 0x02:
		return "mpeg2video"
	case 0x1B:
		return "h264"
	case 0x24:
		return "hevc"
	case 0x10:
		return "mpeg4"
	default:
		return fmt.Sprintf("0x%02x", st)
	}
}

func peekPESPTS(payload []byte) (uint64, bool) {
	if len(payload) < 14 || payload[0] != 0 || payload[1] != 0 || payload[2] != 1 {
		return 0, false
	}
	if payload[7]&0x80 == 0 {
		return 0, false
	}
	p := payload[9:14]
	pts := uint64(p[0]>>1&0x07)<<30 | uint64(p[1])<<22 | uint64(p[2]>>1)<<15 | uint64(p[3])<<7 | uint64(p[4]>>1)
	return pts, true
}

// DurationSec returns the highest video PTS seen in a bounded scan (seconds).
func DurationSec(r io.ReaderAt, size int64) (float64, error) {
	m, err := Probe(r, size)
	if err != nil {
		return 0, err
	}
	return m.Duration, nil
}
