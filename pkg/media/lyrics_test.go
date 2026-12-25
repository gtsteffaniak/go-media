package media

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestLyricsSidecarFormats(t *testing.T) {
	for _, format := range []string{"yaml", "yml", "ttml", "elrc", "lrc", "srt", "vtt"} {
		t.Run(format, func(t *testing.T) {
			dir := t.TempDir()
			require.NoError(t, os.WriteFile(filepath.Join(dir, "song."+format), []byte("hello\n"), 0o644))

			text, got, ok := LyricsSidecar(filepath.Join(dir, "song.mp3"))
			require.True(t, ok)
			require.Equal(t, format, got)
			require.Equal(t, "hello", text)
		})
	}
}

func TestLyricsSidecarSkipsDeniedFiles(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"song.yaml", "song.lrc"} {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(name), 0o644))
	}

	text, format, ok := LyricsSidecar(filepath.Join(dir, "song.mp3"), func(path string) bool {
		return filepath.Ext(path) != ".yaml"
	})
	require.True(t, ok)
	require.Equal(t, "lrc", format)
	require.Equal(t, "song.lrc", text)

	_, _, ok = LyricsSidecar(filepath.Join(dir, "song.mp3"), func(string) bool { return false })
	require.False(t, ok)
}
