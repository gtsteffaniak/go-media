package matroska

import (
	"bytes"
	"errors"
	"io"
	"os"
	"testing"
)

type failingReader struct {
	r   io.ReaderAt
	at  int64
	err error
}

func (f *failingReader) ReadAt(p []byte, off int64) (int, error) {
	if off >= f.at {
		return 0, f.err
	}
	return f.r.ReadAt(p, off)
}

// TestH264KeyframeReadErrorPropagates checks that a failing ReadAt during
// Matroska demuxing (for example a remote Range request timing out) is
// returned as that error instead of being rewrapped as an unsupported codec.
func TestH264KeyframeReadErrorPropagates(t *testing.T) {
	data, err := os.ReadFile("../../testdata/mpeg4_asp_176x144.mkv")
	if err != nil {
		t.Fatal(err)
	}
	h, err := ProbeHeader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	timeout := errors.New("range read timed out")
	r := &failingReader{r: bytes.NewReader(data), at: int64(len(data)) / 3, err: timeout}
	_, err = MPEG4PictureAtSeek(r, int64(len(data)), h, 50)
	if !errors.Is(err, timeout) {
		t.Fatalf("MPEG4PictureAtSeek error = %v, want wrapping %v", err, timeout)
	}
}
