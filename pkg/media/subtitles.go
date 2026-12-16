package media

import (
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"

	"github.com/gtsteffaniak/go-media/internal/format"
	"github.com/gtsteffaniak/go-media/internal/isobmff"
	"github.com/gtsteffaniak/go-media/internal/matroska"
	"github.com/gtsteffaniak/go-media/internal/sniff"
	"github.com/gtsteffaniak/go-media/internal/subtitle"
)

// SubtitleToWebVTT converts a sidecar subtitle file (.srt, .vtt, .ass, .ssa)
// to WebVTT, byte-identical to ffmpeg's "-f webvtt" output for the same file.
// SRT or ASS files with no cues return an error.
func SubtitleToWebVTT(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	ext := filepath.Ext(path)
	return subtitle.SidecarToWebVTT(ext, f)
}

// ListSubtitleTracks returns embedded subtitle streams when supported.
func ListSubtitleTracks(r io.ReaderAt, size int64) ([]SubtitleTrack, error) {
	release, err := acquireSlot(limitProbe, nil, r)
	if err != nil {
		return nil, err
	}
	defer release()
	return listSubtitleTracks(r, size)
}

// listSubtitleTracks is ListSubtitleTracks without taking a read slot, for
// callers that already hold one (Probe).
func listSubtitleTracks(r io.ReaderAt, size int64) ([]SubtitleTrack, error) {
	id, err := sniff.Detect(r, size)
	if err != nil {
		return nil, mapErr(err)
	}
	switch id {
	case format.MKV, format.WebM:
		streams, err := matroska.Streams(r, size)
		if err != nil {
			return nil, mapErr(err)
		}
		return subtitleTracksFromStreams(streams), nil
	case format.MP4:
		streams, err := isobmff.SubtitleTracks(r, size)
		if err != nil {
			return nil, mapErr(err)
		}
		var out []SubtitleTrack
		for _, s := range streams {
			out = append(out, SubtitleTrack{
				Index:    s.Index,
				Codec:    s.Codec,
				Language: s.Language,
				Title:    s.Title,
				Embedded: true,
			})
		}
		return out, nil
	default:
		return nil, nil
	}
}

// ExtractEmbeddedSubtitle returns WebVTT for an embedded subtitle stream
// index, byte-identical to "ffmpeg -map 0:<index> -f webvtt" for Matroska text
// tracks and MP4 tx3g (see the package doc for the few intentional
// differences). Bitmap tracks such as PGS, VobSub and DVB return
// ErrUnsupported with a message naming the format.
func ExtractEmbeddedSubtitle(r io.ReaderAt, size int64, streamIndex int) (string, error) {
	release, err := acquireSlot(limitProbe, nil, r)
	if err != nil {
		return "", err
	}
	defer release()
	id, err := sniff.Detect(r, size)
	if err != nil {
		return "", mapErr(err)
	}
	switch id {
	case format.MKV, format.WebM:
		vtt, err := matroska.ExtractSubtitleWebVTT(r, size, streamIndex)
		return vtt, mapErr(err)
	case format.MP4:
		vtt, err := isobmff.ExtractSubtitleWebVTT(r, size, streamIndex)
		return vtt, mapErr(err)
	default:
		return "", Unsupported("subtitle extract", string(id))
	}
}

// ExtractEmbeddedSubtitleWindow returns WebVTT for the cues of an embedded
// subtitle stream that start in [start, start+duration) seconds on the
// container clock. Cue times are relative to start (a cue at 5 s in a window
// starting at 4.25 s is written at 00:00.750) and cue ends are not clipped to
// the window. Cues that start before start are not included. A window with no
// cues returns "WEBVTT\n".
//
// It matches go-ffmpeg's ExtractSubtitleWindow, which runs ffmpeg over a
// concat inpoint/outpoint window. For Matroska/WebM it reads from the first
// Cluster up to the first Cluster more than 32768 ticks past the window end.
// It does not skip Clusters before the window, because a laced block's later
// laces can start arbitrarily after the block and so sit in a much earlier
// Cluster (Cues are not used either). Before the window it reads only
// Cluster and block headers and subtitle payloads, never other tracks'
// media, so the read grows with the window's position but not with the rest
// of the file. For MP4 only the subtitle
// payload reads are limited to the cues in range: building the sample
// references and expanding the stts table still process every sample, so
// metadata work and allocation can grow with the total sample count.
//
// start and duration must be finite, duration must be positive and
// streamIndex non-negative; otherwise a plain error is returned. Unsupported containers and codecs
// (bitmap subtitles, stpp/TTML tracks, unknown codecs) return
// ErrUnsupported, so callers can fall back to ffmpeg.
func ExtractEmbeddedSubtitleWindow(r io.ReaderAt, size int64, streamIndex int, start, duration float64) (string, error) {
	if streamIndex < 0 || math.IsNaN(start) || math.IsInf(start, 0) ||
		math.IsNaN(duration) || math.IsInf(duration, 0) || duration <= 0 || math.IsInf(start+duration, 0) {
		return "", errors.New("invalid subtitle interval")
	}
	// Subtitle reads share the probe limiter with ExtractEmbeddedSubtitle.
	release, slotErr := acquireSlot(limitProbe, nil, r)
	if slotErr != nil {
		return "", slotErr
	}
	defer release()
	id, err := sniff.Detect(r, size)
	if err != nil {
		return "", mapErr(err)
	}
	switch id {
	case format.MKV, format.WebM:
		vtt, err := matroska.ExtractSubtitleWindowWebVTT(r, size, streamIndex, start, duration)
		return vtt, mapErr(err)
	case format.MP4:
		vtt, err := isobmff.ExtractSubtitleWindowWebVTT(r, size, streamIndex, start, duration)
		return vtt, mapErr(err)
	default:
		return "", Unsupported("subtitle window extract", string(id))
	}
}

// ExternalSubtitleTracks lists sidecar subtitles sharing a base name with videoPath.
func ExternalSubtitleTracks(videoPath string, siblingNames []string) []SubtitleTrack {
	videoStem := strings.TrimSuffix(filepath.Base(videoPath), filepath.Ext(videoPath))
	var out []SubtitleTrack
	for _, name := range siblingNames {
		low := strings.ToLower(filepath.Ext(name))
		if low != ".srt" && low != ".vtt" && low != ".ass" && low != ".ssa" {
			continue
		}
		fileBase := strings.TrimSuffix(name, filepath.Ext(name))
		langExt := filepath.Ext(fileBase)
		fileBase2 := strings.TrimSuffix(fileBase, langExt)
		if fileBase != videoStem && fileBase2 != videoStem {
			continue
		}
		// "video.en.srt" carries a 2 or 3 letter language suffix.
		language := ""
		// Only a suffix added after the video stem counts, and it must be letters.
		if fileBase2 == videoStem {
			if l := strings.TrimPrefix(langExt, "."); (len(l) == 2 || len(l) == 3) && isASCIILetters(l) {
				language = l
			}
		}
		out = append(out, SubtitleTrack{
			Name:     name,
			Language: language,
			Embedded: false,
			Codec:    strings.TrimPrefix(low, "."),
		})
	}
	return out
}

// isASCIILetters reports whether s is non-empty and only ASCII letters.
func isASCIILetters(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i] | 0x20
		if c < 'a' || c > 'z' {
			return false
		}
	}
	return true
}
