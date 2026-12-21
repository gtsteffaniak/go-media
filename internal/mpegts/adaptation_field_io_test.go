package ts

import (
	"bytes"
	"errors"
	"io"
	"testing"

	"github.com/gtsteffaniak/go-media/internal/mpeg2video/bitreader"
)

type adaptationFaultReader struct {
	r         *bytes.Reader
	remaining int
	err       error
}

func (r *adaptationFaultReader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if r.remaining == 0 {
		return 0, r.err
	}
	n, err := r.r.Read(p[:min(len(p), r.remaining)])
	r.remaining -= n
	return n, err
}

func TestAdaptationReadsPreserveSourceError(t *testing.T) {
	source := errors.New("source transfer interrupted")
	for _, tc := range []struct {
		name  string
		valid []byte
		stop  int
	}{
		{"field stuffing", []byte{2, 0, 0xff}, 2},
		{"extension stuffing", []byte{4, 0x01, 2, 0x1f, 0xff}, 4},
		{"private data length", []byte{3, 0x02, 1, 0xab}, 2},
		{"extension length", []byte{3, 0x01, 1, 0x1f}, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, _, err := newAdaptationField(bitreader.NewReader(bytes.NewReader(tc.valid))); err != nil {
				t.Fatalf("valid adaptation field: %v", err)
			}
			for _, read := range []struct{ cause, want error }{
				{source, source},
				{io.EOF, io.ErrUnexpectedEOF},
			} {
				r := &adaptationFaultReader{r: bytes.NewReader(tc.valid), remaining: tc.stop, err: read.cause}
				if _, _, err := newAdaptationField(bitreader.NewReader(r)); err != read.want {
					t.Errorf("source error %v: got %v, want %v", read.cause, err, read.want)
				}
			}
		})
	}
}
