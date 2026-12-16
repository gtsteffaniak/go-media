package isobmff

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
)

type readCallCounter struct {
	r io.ReaderAt
	n atomic.Int64
}

func (c *readCallCounter) ReadAt(p []byte, off int64) (int, error) {
	c.n.Add(1)
	return c.r.ReadAt(p, off)
}

func TestOpenFileMetaHEVCNoExtraStsdWalk(t *testing.T) {
	hevcPath := hevcProbeFixture(t)
	h264Path := h264ProbeFixture(t)

	hevcReads := readAtCallsOpenFileMeta(t, hevcPath)
	h264Reads := readAtCallsOpenFileMeta(t, h264Path)

	meta, err := OpenFileMeta(openFixture(t, hevcPath), fileSize(t, hevcPath))
	require.NoError(t, err)
	streams := meta.Streams()
	require.NotEmpty(t, streams)
	require.Equal(t, "hevc", streams[0].Codec)

	// HEVC must not pay an extra stsd walk versus H.264 on the same layout.
	require.LessOrEqual(t, hevcReads, h264Reads+2,
		"HEVC ReadAt=%d H.264 ReadAt=%d", hevcReads, h264Reads)
}

func readAtCallsOpenFileMeta(t *testing.T, path string) int64 {
	t.Helper()
	f, err := os.Open(path)
	require.NoError(t, err)
	defer f.Close()
	st, err := f.Stat()
	require.NoError(t, err)
	cr := &readCallCounter{r: f}
	_, err = OpenFileMeta(cr, st.Size())
	require.NoError(t, err)
	return cr.n.Load()
}

func openFixture(t *testing.T, path string) io.ReaderAt {
	t.Helper()
	f, err := os.Open(path)
	require.NoError(t, err)
	t.Cleanup(func() { _ = f.Close() })
	return f
}

func fileSize(t *testing.T, path string) int64 {
	t.Helper()
	st, err := os.Stat(path)
	require.NoError(t, err)
	return st.Size()
}

func hevcProbeFixture(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "hevc.mp4")
	clip := filepath.Join("..", "..", "test", "data", "reference_1080_10s.mp4")
	out, err := exec.Command("ffmpeg", "-y", "-hide_banner", "-loglevel", "error",
		"-i", clip, "-t", "1", "-vf", "scale=320:180", "-c:v", "libx265", "-tag:v", "hvc1",
		"-pix_fmt", "yuv420p", "-an", path).CombinedOutput()
	if err != nil {
		t.Fatalf("ffmpeg libx265 failed to build the HEVC fixture: %v: %s", err, out)
	}
	return path
}

func h264ProbeFixture(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "h264.mp4")
	clip := filepath.Join("..", "..", "test", "data", "reference_1080_10s.mp4")
	out, err := exec.Command("ffmpeg", "-y", "-hide_banner", "-loglevel", "error",
		"-i", clip, "-t", "1", "-vf", "scale=320:180", "-c:v", "libx264", "-pix_fmt", "yuv420p",
		"-profile:v", "baseline", "-an", path).CombinedOutput()
	if err != nil {
		t.Fatalf("ffmpeg libx264 failed to build the H.264 fixture: %v: %s", err, out)
	}
	return path
}