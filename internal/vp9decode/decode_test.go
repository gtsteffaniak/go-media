package vp9decode_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/gtsteffaniak/go-media/internal/matroska"
	"github.com/gtsteffaniak/go-media/internal/vp9decode"
)

func TestVP9PictureAtSeekWebM(t *testing.T) {
	path := vp9Fixture(t)
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		t.Fatal(err)
	}
	hdr, err := matroska.ProbeHeader(f, st.Size())
	if err != nil {
		t.Fatal(err)
	}
	pic, err := matroska.VP9PictureAtSeek(f, st.Size(), hdr, 10, true)
	if err != nil {
		t.Fatal(err)
	}
	if pic == nil {
		t.Fatal("no picture")
	}
	defer pic.Release()
	if pic.Width < 16 || pic.Height < 16 {
		t.Fatalf("unexpected size %dx%d", pic.Width, pic.Height)
	}
	ycc := vp9decode.PictureThumbYCbCr(pic)
	if ycc == nil || len(ycc.YCbCr.Y) == 0 {
		t.Fatal("empty Y plane")
	}
}

func vp9Fixture(t *testing.T) string {
	t.Helper()
	if p := os.Getenv("GOMEDIA_VP9_WEBM"); p != "" {
		return p
	}
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Fatalf("ffmpeg is required to build the VP9 fixture but is not on PATH: %v", err)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "vp9.webm")
	out, err := exec.Command("ffmpeg", "-v", "error", "-y",
		"-f", "lavfi", "-i", "testsrc2=size=320x240:rate=30",
		"-t", "2", "-c:v", "libvpx-vp9", "-b:v", "800k", "-an", path).CombinedOutput()
	if err != nil {
		t.Fatalf("ffmpeg: %v\n%s", err, out)
	}
	return path
}

// TestVP9KeyframeSnapDefault checks that the default (non-exact) seek returns
// the keyframe at or before the target: at 10% it must equal the picture
// decoded at the very start of the clip, where the first keyframe sits.
func TestVP9KeyframeSnapDefault(t *testing.T) {
	path := vp9Fixture(t)
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		t.Fatal(err)
	}
	hdr, err := matroska.ProbeHeader(f, st.Size())
	if err != nil {
		t.Fatal(err)
	}
	snapped, err := matroska.VP9PictureAtSeek(f, st.Size(), hdr, 10, false)
	if err != nil || snapped == nil {
		t.Fatalf("snapped: %v", err)
	}
	defer snapped.Release()
	first, err := matroska.VP9PictureAtSeek(f, st.Size(), hdr, 0.001, true)
	if err != nil || first == nil {
		t.Fatalf("first: %v", err)
	}
	defer first.Release()
	if snapped.Width != first.Width || snapped.Height != first.Height {
		t.Fatal("size mismatch")
	}
	for y := range first.Height {
		a, b := y*snapped.Stride[0], y*first.Stride[0]
		if string(snapped.Data[0][a:a+first.Width]) != string(first.Data[0][b:b+first.Width]) {
			t.Fatal("default seek did not return the first keyframe")
		}
	}
}
