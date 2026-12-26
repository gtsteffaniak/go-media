package media

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestLyricsSidecarFormats(t *testing.T) {
	for _, format := range []string{"yaml", "yml", "ttml", "elrc", "lrc", "srt", "vtt"} {
		t.Run(format, func(t *testing.T) {
			dir := t.TempDir()
			content := "hi"
			if format == "yaml" || format == "yml" {
				content = "plain: hi"
			}
			require.NoError(t, os.WriteFile(filepath.Join(dir, "song."+format), []byte(content+"\n"), 0o644))

			text, got, ok := LyricsSidecar(filepath.Join(dir, "song.mp3"))
			require.True(t, ok)
			require.Equal(t, format, got)
			require.Equal(t, content, text)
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

func TestHasLyricsSidecar(t *testing.T) {
	dir := t.TempDir()
	song := filepath.Join(dir, "song.mp3")
	require.NoError(t, os.WriteFile(filepath.Join(dir, "song.yaml"), []byte(" \n"), 0o644))
	require.False(t, HasLyricsSidecar(song))

	late := append([]byte(strings.Repeat(" ", 5000)), "hello"...)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "song.lrc"), late, 0o644))
	require.True(t, HasLyricsSidecar(song))
	require.False(t, HasLyricsSidecar(song, func(string) bool { return false }))
}

func TestHasLyricsSidecarSplitWhitespace(t *testing.T) {
	dir := t.TempDir()
	blank := strings.Repeat(" ", 4095) + "\u3000"
	require.NoError(t, os.WriteFile(filepath.Join(dir, "song.lrc"), []byte(blank), 0o644))

	_, _, ok := LyricsSidecar(filepath.Join(dir, "song.mp3"))
	require.False(t, ok)
	require.False(t, HasLyricsSidecar(filepath.Join(dir, "song.mp3")))
}

func TestLyricsSidecarSkipsOtherYAML(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "song.yml"), []byte("password: x\n"), 0o644))

	text, _, ok := LyricsSidecar(filepath.Join(dir, "song.mp3"))
	require.False(t, ok)
	require.Empty(t, text)
	require.False(t, HasLyricsSidecar(filepath.Join(dir, "song.mp3")))
}

func TestLyricsSidecarQuotedKeys(t *testing.T) {
	for _, content := range []string{`"plain": Hello`, `'lines': []`} {
		dir := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(dir, "song.yaml"), []byte(content), 0o644))
		require.NoError(t, os.WriteFile(filepath.Join(dir, "song.lrc"), []byte("lower priority"), 0o644))

		text, format, ok := LyricsSidecar(filepath.Join(dir, "song.mp3"))
		require.True(t, ok)
		require.Equal(t, "yaml", format)
		require.Equal(t, content, text)
		require.True(t, HasLyricsSidecar(filepath.Join(dir, "song.mp3")))
	}
}

func TestIsLyricsfile(t *testing.T) {
	for content, want := range map[string]bool{
		"meta: &plain title\n*plain: Hello": false,
		"meta: &k plain\n*k : Hello":        true,
		"  plain: Hello":                    true,
		"{plain: Hello}":                    true,
		"notes: |\n  plain: x\n":            false,
		"meta: {lines: []}":                 false,
		"- plain: Hello":                    false,
		"plain: [unclosed":                  false,
	} {
		require.Equal(t, want, isLyricsfile([]byte(content)), content)
	}
}
