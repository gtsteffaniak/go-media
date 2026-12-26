package media

import (
	"bufio"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/gtsteffaniak/go-media/internal/sniff"
	"github.com/gtsteffaniak/go-media/internal/tagread"
)

var lyricsSidecarExts = []string{".yaml", ".yml", ".ttml", ".elrc", ".lrc", ".srt", ".vtt"}

// lyricsfileKey tells a lyricsfile apart from other YAML beside the media
var lyricsfileKey = regexp.MustCompile(`(?m)^\x{FEFF}?(?:lines|plain|"(?:lines|plain)"|'(?:lines|plain)')[ \t]*:`)

func isYAML(ext string) bool { return ext == ".yaml" || ext == ".yml" }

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
		if isYAML(ext) && !lyricsfileKey.Match(data) {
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

// HasLyricsSidecar is like LyricsSidecar but stops at the first non-space character.
func HasLyricsSidecar(mediaPath string, allow ...func(path string) bool) (found bool) {
	eachLyricsSidecar(mediaPath, allow, func(path, ext string) bool {
		f, err := os.Open(path)
		if err != nil {
			return false
		}
		defer f.Close()
		r := bufio.NewReader(f)
		if isYAML(ext) {
			found = lyricsfileKey.MatchReader(r)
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

// HasLyrics reports embedded lyrics or a readable sidecar.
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
