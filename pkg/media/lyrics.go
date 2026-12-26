package media

import (
	"bufio"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	"github.com/gtsteffaniak/go-media/internal/sniff"
	"github.com/gtsteffaniak/go-media/internal/tagread"
	"go.yaml.in/yaml/v3"
)

var lyricsSidecarExts = []string{".yaml", ".yml", ".ttml", ".elrc", ".lrc", ".srt", ".vtt"}

func isYAML(ext string) bool { return ext == ".yaml" || ext == ".yml" }

// isLyricsfile tells a lyricsfile apart from other YAML beside the media.
func isLyricsfile(data []byte) bool {
	var doc yaml.Node
	if yaml.Unmarshal(data, &doc) != nil || len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return false
	}
	pairs := doc.Content[0].Content
	for i := 0; i < len(pairs); i += 2 {
		key := pairs[i]
		if key.Kind == yaml.AliasNode {
			key = key.Alias
		}
		if key.Value == "lines" || key.Value == "plain" {
			return true
		}
	}
	return false
}

// LyricsFromReader returns embedded lyrics and a format hint ("embedded").
func LyricsFromReader(r io.ReaderAt, size int64) (string, string, error) {
	release, err := acquireSlot(limitProbe, nil, r)
	if err != nil {
		return "", "", err
	}
	defer release()
	return tagread.Lyrics(r, size)
}

// LyricsSidecar reads a sidecar lyrics file next to mediaPath if present.
// When allow is given, candidates it rejects are skipped without being read.
func LyricsSidecar(mediaPath string, allow ...func(path string) bool) (text, format string, ok bool) {
	eachLyricsSidecar(mediaPath, allow, func(path, ext string) bool {
		data, err := os.ReadFile(path)
		if err != nil {
			return false
		}
		if isYAML(ext) && !isLyricsfile(data) {
			return false
		}
		if text = strings.TrimSpace(string(data)); text == "" {
			return false
		}
		format, ok = strings.TrimPrefix(ext, "."), true
		return true
	})
	return text, format, ok
}

// HasLyricsSidecar is like LyricsSidecar but stops at the first non-space character (except for YAML).
func HasLyricsSidecar(mediaPath string, allow ...func(path string) bool) (found bool) {
	eachLyricsSidecar(mediaPath, allow, func(path, ext string) bool {
		f, err := os.Open(path)
		if err != nil {
			return false
		}
		defer f.Close()
		r := bufio.NewReader(f)
		if isYAML(ext) {
			data, err := io.ReadAll(r)
			found = err == nil && isLyricsfile(data)
			return found
		}
		for !found {
			c, _, err := r.ReadRune()
			if err != nil {
				break
			}
			found = !unicode.IsSpace(c)
		}
		return found
	})
	return found
}

// eachLyricsSidecar calls use on each readable candidate until it returns true.
func eachLyricsSidecar(mediaPath string, allow []func(path string) bool, use func(path, ext string) bool) {
	clean := filepath.Clean(mediaPath)
	name := strings.TrimSuffix(clean, filepath.Ext(clean))
	for _, ext := range lyricsSidecarExts {
		path := name + ext
		if slices.ContainsFunc(allow, func(f func(string) bool) bool { return f != nil && !f(path) }) {
			continue
		}
		info, err := os.Lstat(path)
		if err != nil || !info.Mode().IsRegular() || info.Size() > 15*1024*1024 {
			continue
		}
		if use(path, ext) {
			return
		}
	}
}

// HasLyrics reports embedded lyrics or a sidecar found by HasLyricsSidecar.
func HasLyrics(r io.ReaderAt, size int64, mediaPath string) bool {
	if HasLyricsSidecar(mediaPath) {
		return true
	}
	fmt, err := sniff.Detect(r, size)
	if err != nil {
		return false
	}
	return tagread.HasEmbeddedLyrics(r, size, fmt)
}
