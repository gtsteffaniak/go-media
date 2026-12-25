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
