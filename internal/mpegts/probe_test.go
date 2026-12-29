package ts

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"testing"
)

func TestProbeMPEG2TSFixture(t *testing.T) {
	path := "../../.assets/video/mpegts_mpeg2.ts"
	if _, err := os.Stat(path); err != nil {
		t.Skip("compare asset not generated")
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	st, err := f.Stat()
	if err != nil {
		t.Fatal(err)
	}
	m, err := Probe(f, st.Size())
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Streams) != 1 {
		for _, s := range m.Streams {
			t.Logf("stream type=0x%02x codec=%s pid=0x%x", s.StreamType, s.Codec, s.PID)
		}
		t.Fatalf("streams=%d want 1", len(m.Streams))
	}
	if m.Streams[0].Codec != "mpeg2video" {
		t.Fatalf("codec=%s", m.Streams[0].Codec)
	}
	if m.Duration < 4.5 || m.Duration > 5.5 {
		t.Fatalf("duration=%v want ~5.1s", m.Duration)
	}
}

// boundedTSReaderAt serves a huge virtual TS file by repeating real packets
// and rejects reads into the middle region. It counts ReadAt calls/bytes so a
// regression to full-file or per-packet scanning fails the test.
type boundedTSReaderAt struct {
	packets []byte
	// tailPackets, when set, replaces the last ptsProbeWindow bytes so tests
	// can model a file whose tail contains no video PTS.
	tailPackets []byte
	size        int64
	calls       int
	bytesRead   int64
	middleRead  int
}

func (r *boundedTSReaderAt) ReadAt(p []byte, off int64) (int, error) {
	r.calls++
	r.bytesRead += int64(len(p))
	headEnd := int64(ptsProbeWindow)
	tailStart := r.size - int64(ptsProbeWindow) - int64(m2tsStride)
	if off >= headEnd && off < tailStart {
		r.middleRead++
		return 0, fmt.Errorf("read middle region off=%d len=%d", off, len(p))
	}
	if off < 0 || off >= r.size {
		return 0, io.EOF
	}
	var n int
	for n < len(p) {
		pattern := r.packets
		if len(r.tailPackets) > 0 && off >= r.size-int64(ptsProbeWindow)-int64(m2tsStride) {
			pattern = r.tailPackets
		}
		pos := (off + int64(n)) % int64(len(pattern))
		chunk := copy(p[n:], pattern[pos:])
		if chunk == 0 {
			break
		}
		n += chunk
	}
	if off+int64(len(p)) > r.size {
		excess := int((off + int64(len(p))) - r.size)
		n -= excess
		return n, io.EOF
	}
	return n, nil
}

func TestProbeSmallMPEGTSFixture(t *testing.T) {
	data, err := os.ReadFile("../../testdata/mpeg2_176x144.ts")
	if err != nil {
		t.Fatal(err)
	}
	m, err := Probe(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Streams) != 1 || m.Streams[0].Codec != "mpeg2video" {
		t.Fatalf("streams=%+v want one mpeg2video", m.Streams)
	}
	if m.Duration < 1.5 || m.Duration > 2.5 {
		t.Fatalf("duration=%v want ~1.96s", m.Duration)
	}
}

func TestProbeMPEGTSBoundedReads(t *testing.T) {
	fixture, err := os.ReadFile("../../testdata/mpeg2_176x144.ts")
	if err != nil {
		t.Fatal(err)
	}
	if len(fixture)%packetSize != 0 {
		t.Fatalf("fixture length %d not a multiple of %d", len(fixture), packetSize)
	}
	size := (int64(4)<<30 + 123456789) / packetSize * packetSize
	ra := &boundedTSReaderAt{packets: fixture, size: size}

	m, err := Probe(ra, size)
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Streams) == 0 || m.Streams[0].Codec != "mpeg2video" {
		t.Fatalf("streams=%+v want mpeg2video", m.Streams)
	}
	if m.Duration <= 0 {
		t.Fatalf("duration=%v want > 0", m.Duration)
	}
	if ra.middleRead != 0 {
		t.Fatalf("read TS middle region %d times", ra.middleRead)
	}
	if ra.calls > 100 || ra.bytesRead > 6<<20 {
		t.Fatalf("bounded scan should use <=100 chunk reads and <=6MiB, got calls=%d bytes=%d", ra.calls, ra.bytesRead)
	}
}

func TestProbeMPEGTSDurationUnknownWhenTailHasNoVideoPTS(t *testing.T) {
	fixture, err := os.ReadFile("../../testdata/mpeg2_176x144.ts")
	if err != nil {
		t.Fatal(err)
	}
	nullPacket := make([]byte, packetSize)
	nullPacket[0] = SyncByte
	nullPacket[1] = 0x1F
	nullPacket[2] = 0xFF
	nullPacket[3] = 0x10
	for i := 4; i < len(nullPacket); i++ {
		nullPacket[i] = 0xFF
	}
	size := (int64(4)<<30 + 123456789) / packetSize * packetSize
	ra := &boundedTSReaderAt{packets: fixture, tailPackets: nullPacket, size: size}

	m, err := Probe(ra, size)
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Streams) == 0 || m.Streams[0].Codec != "mpeg2video" {
		t.Fatalf("streams=%+v want mpeg2video", m.Streams)
	}
	if m.Duration != 0 {
		t.Fatalf("duration=%v want 0 when tail has no video PTS", m.Duration)
	}
	if ra.middleRead != 0 {
		t.Fatalf("read TS middle region %d times", ra.middleRead)
	}
	if ra.calls > 100 || ra.bytesRead > 6<<20 {
		t.Fatalf("bounded scan should use <=100 chunk reads and <=6MiB, got calls=%d bytes=%d", ra.calls, ra.bytesRead)
	}
}
