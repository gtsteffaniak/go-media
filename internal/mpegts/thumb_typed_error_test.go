package ts

import (
	"bytes"
	"errors"
	"testing"

	"github.com/gtsteffaniak/go-media/internal/errs"
)

func TestH264SeekKeyframeESWithoutIDRIsUnsupportedProfile(t *testing.T) {
	const pid = 0x100
	pkt := make([]byte, packetSize)
	pkt[0] = SyncByte
	pkt[1] = 0x40 | byte(pid>>8) // PUSI + PID high
	pkt[2] = byte(pid & 0xFF)    // PID low
	pkt[3] = 0x10                // payload only
	// PES header (no PTS) followed by Annex B SPS/PPS and a non-IDR slice.
	payload := []byte{
		0x00, 0x00, 0x01, 0xE0, 0x00, 0x00, 0x80, 0x00, 0x00,
		0x00, 0x00, 0x00, 0x01, 0x67, 0x42, 0x00, 0x1e,
		0x00, 0x00, 0x00, 0x01, 0x68, 0xCE, 0x38, 0x80,
		0x00, 0x00, 0x00, 0x01, 0x41, 0x9A, 0x00,
	}
	copy(pkt[4:], payload)
	r := bytes.NewReader(pkt)
	meta := &Meta{Layout: Layout{Stride: packetSize}, VideoPID: pid, VideoTyp: 0x1B}

	_, err := h264SeekKeyframeES(r, int64(len(pkt)), meta, 0)
	if err == nil {
		t.Fatal("want an error for an H.264 stream without an IDR")
	}
	if !errors.Is(err, errs.UnsupportedProfile) {
		t.Fatalf("err = %v, want UnsupportedProfile", err)
	}
}
