package isobmff

import (
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// TestProbeHEVCKeepsUpWithFFprobe checks go-media OpenFileMeta stays within 2x
// ffprobe on a small HEVC MP4 after the file is warm in the page cache.
func TestProbeHEVCKeepsUpWithFFprobe(t *testing.T) {
	path := hevcProbeFixture(t)
	warmFile(path)

	goMs := medianDurationMs(t, 5, func() time.Duration {
		f, err := os.Open(path)
		require.NoError(t, err)
		defer f.Close()
		st, err := f.Stat()
		require.NoError(t, err)
		start := time.Now()
		_, err = OpenFileMeta(f, st.Size())
		require.NoError(t, err)
		return time.Since(start)
	})
	ffMs := medianDurationMs(t, 5, func() time.Duration {
		start := time.Now()
		out, err := exec.Command("ffprobe", "-v", "error", "-show_entries", "format=duration",
			"-of", "default=noprint_wrappers=1:nokey=1", path).CombinedOutput()
		require.NoError(t, err, string(out))
		return time.Since(start)
	})
	require.Greater(t, ffMs, 1.0)
	require.LessOrEqual(t, goMs, 2.0*ffMs+1.0, "go-media %.2fms ffprobe %.2fms", goMs, ffMs)
}

func warmFile(path string) {
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	_ = os.WriteFile(path, data, 0o600)
}

func medianDurationMs(t *testing.T, runs int, fn func() time.Duration) float64 {
	t.Helper()
	d := make([]float64, runs)
	for i := range runs {
		d[i] = float64(fn()) / float64(time.Millisecond)
	}
	// simple median for small runs
	for i := 0; i < len(d); i++ {
		for j := i + 1; j < len(d); j++ {
			if d[j] < d[i] {
				d[i], d[j] = d[j], d[i]
			}
		}
	}
	return d[len(d)/2]
}
