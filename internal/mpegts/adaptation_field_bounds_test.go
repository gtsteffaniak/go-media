package ts

import (
	"bytes"
	"errors"
	"io"
	"testing"

	"github.com/gtsteffaniak/go-media/internal/mpeg2video/bitreader"
)

func TestPacketRejectsMalformedAdaptationLengths(t *testing.T) {
	cases := []struct {
		name string
		data []byte
	}{
		{"private data overruns field", []byte{0x02, 0x02, 0x05}},
		{"extension overruns field", []byte{0x02, 0x01, 0x05}},
		{"adaptation exceeds packet", []byte{0xff}},
		{"PCR truncated within adaptation", []byte{0x01, 0x10}},
		{"extension nested LTW truncated", []byte{0x03, 0x01, 0x01, 0x80}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pkt := make([]byte, 188)
			pkt[0], pkt[1], pkt[2], pkt[3] = 0x47, 0x40, 0x00, 0x30
			copy(pkt[4:], tc.data)
			for i := 4 + len(tc.data); i < len(pkt); i++ {
				pkt[i] = 0xff
			}
			_, err := NewPacket(bitreader.NewReader(bytes.NewReader(pkt)))
			if !errors.Is(err, io.ErrUnexpectedEOF) {
				t.Fatalf("NewPacket error = %v; want unexpected EOF", err)
			}
		})
	}
}

func TestPacketAcceptsValidAdaptationAndStuffing(t *testing.T) {
	pkt := make([]byte, 188)
	pkt[0], pkt[1], pkt[2], pkt[3] = 0x47, 0x40, 0x00, 0x30
	// Flags enable private data; one data byte followed by one stuffing byte.
	copy(pkt[4:], []byte{0x04, 0x02, 0x01, 0xab, 0xff})
	p, err := NewPacket(bitreader.NewReader(bytes.NewReader(pkt)))
	if err != nil {
		t.Fatal(err)
	}
	if p.AdaptationField.TransportPrivateData == nil || !bytes.Equal(p.AdaptationField.TransportPrivateData.data, []byte{0xab}) {
		t.Fatalf("unexpected private data: %+v", p.AdaptationField.TransportPrivateData)
	}
	if len(p.Payload) != 179 {
		t.Fatalf("payload size = %d, want 179", len(p.Payload))
	}
}
