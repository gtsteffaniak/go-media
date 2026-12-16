package main

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/gtsteffaniak/go-media/pkg/media"
)

// The checks in this file feed the report's Subtitles section. They go past the
// `subtitles` check (track list, codec, language, cue count) and compare the
// WebVTT text itself:
//
//   - subtitle_extract: every embedded text track and every sidecar file must
//     convert to exactly the bytes `ffmpeg -map 0:s:N -f webvtt` writes.
//   - subtitle_window: media.ExtractEmbeddedSubtitleWindow must return exactly
//     what go-ffmpeg's ExtractSubtitleWindow command returns (ffmpeg reading a
//     concat inpoint/outpoint window). Time per call is recorded for both, which
//     is the number that matters for interactive playback.
//
// Both emit a row only for assets that carry subtitles.

// subtitleCheckAsset reports whether subtitle_extract / subtitle_window apply:
// the asset is not a still image and has an embedded subtitle stream or a
// subtitle sidecar.
func subtitleCheckAsset(a Asset, ff FFProbeResult) bool {
	if isStillImageAsset(a.ID) {
		return false
	}
	for _, s := range ff.Streams {
		if s.CodecType == "subtitle" {
			return true
		}
	}
	return fixtureHasSubtitleSidecars(a)
}

// subtitlePair is an embedded text track both sides can be asked about.
type subtitlePair struct {
	goTrack media.SubtitleTrack
	ffIndex int // absolute ffprobe stream index (for -map 0:N)
	ffOrd   int // position among subtitle streams (for -map 0:s:N)
	ffVTT   string
}

// textSubtitlePairs pairs go-media's embedded tracks with ffprobe's subtitle
// streams in order, drops bitmap tracks and codecs ffmpeg has no decoder for,
// and returns ffmpeg's full-track WebVTT with the time it took.
//
// unmatched lists embedded tracks that have no comparison partner: go-media
// and ffprobe list a different number of subtitle tracks, so some track on
// either side is never compared. Callers report them as differences.
func textSubtitlePairs(a Asset, f *fileAt, ff FFProbeResult) (pairs []subtitlePair, ffMS float64, skipped, unmatched []string, err error) {
	var ffSubs []FFProbeStream
	for _, s := range ff.Streams {
		if s.CodecType == "subtitle" {
			ffSubs = append(ffSubs, s)
		}
	}
	if len(ffSubs) == 0 {
		return nil, 0, nil, nil, nil
	}
	tracks, listErr := media.ListSubtitleTracks(f, f.Size())
	if listErr != nil {
		// ffprobe lists subtitle streams, so a listing failure is a difference,
		// not an asset without subtitles. An unsupported error keeps its status.
		if errors.Is(listErr, media.ErrUnsupported) {
			return nil, 0, nil, nil, listErr
		}
		return nil, 0, nil, []string{fmt.Sprintf("go-media lists no subtitle tracks (%v), ffprobe lists %d", listErr, len(ffSubs))}, nil
	}
	if len(tracks) != len(ffSubs) {
		unmatched = append(unmatched, fmt.Sprintf("embedded track count: go-media=%d ffprobe=%d", len(tracks), len(ffSubs)))
	}
	for i := 0; i < len(tracks) && i < len(ffSubs); i++ {
		codec := normalizeSubtitleCodec(ffSubs[i].CodecName)
		if imageSubtitleCodecs[codec] {
			skipped = append(skipped, fmt.Sprintf("track %d %s is a bitmap format", i, codec))
			continue
		}
		start := time.Now()
		vtt, ffErr := ffmpegWebVTT(a.Path, fmt.Sprintf("0:s:%d", i))
		elapsed := msSince(start)
		if ffErr != nil {
			if strings.Contains(ffErr.Error(), "no decoder found") {
				skipped = append(skipped, fmt.Sprintf("track %d %s has no ffmpeg decoder", i, codec))
				continue
			}
			return nil, 0, nil, nil, fmt.Errorf("track %d: %w", i, ffErr)
		}
		ffMS += elapsed
		pairs = append(pairs, subtitlePair{goTrack: tracks[i], ffIndex: ffSubs[i].Index, ffOrd: i, ffVTT: vtt})
	}
	return pairs, ffMS, skipped, unmatched, nil
}

// firstDifference describes where two texts first differ.
func firstDifference(got, want string) string {
	n := min(len(got), len(want))
	i := 0
	for i < n && got[i] == want[i] {
		i++
	}
	clip := func(s string) string {
		lo := max(0, i-20)
		hi := min(len(s), i+40)
		return strconv.Quote(s[lo:hi])
	}
	return fmt.Sprintf("first difference at byte %d (go-media %d bytes, ffmpeg %d): go-media …%s ffmpeg …%s",
		i, len(got), len(want), clip(got), clip(want))
}

// checkSubtitleExtract compares the WebVTT bytes of every embedded text track
// and sidecar file with ffmpeg's.
func checkSubtitleExtract(a Asset, ff FFProbeResult, err error) (CheckResult, bool) {
	res := CheckResult{AssetID: a.ID, Check: CheckSubtitleExtract}
	if err != nil {
		res.Status = StatusError
		res.Detail = err.Error()
		return res, true
	}
	if !subtitleCheckAsset(a, ff) {
		return res, false
	}
	f, err := openAsset(a)
	if err != nil {
		res.Status = StatusError
		res.Detail = err.Error()
		return res, true
	}
	pairs, ffMS, skipped, unmatched, err := textSubtitlePairs(a, f, ff)
	if err != nil {
		res.Status = classifyGoErr(err)
		res.goErr = err
		res.Detail = err.Error()
		return res, true
	}
	diffs := append([]string{}, unmatched...)
	var typedUnsupported, matched int
	// unsupported names every track go-media rejected while ffmpeg converted it.
	var unsupported []string
	for _, p := range pairs {
		start := time.Now()
		got, gErr := media.ExtractEmbeddedSubtitle(f, f.Size(), p.goTrack.Index)
		res.GoMediaMS += msSince(start)
		switch {
		case errors.Is(gErr, media.ErrUnsupported):
			typedUnsupported++
			unsupported = append(unsupported, fmt.Sprintf("track %d (%s): %v", p.ffOrd, p.goTrack.Codec, gErr))
			res.goErr = gErr
		case gErr != nil:
			diffs = append(diffs, fmt.Sprintf("track %d: go-media error %v", p.ffOrd, gErr))
		case got != p.ffVTT:
			diffs = append(diffs, fmt.Sprintf("track %d (%s): %s", p.ffOrd, p.goTrack.Codec, firstDifference(got, p.ffVTT)))
		default:
			matched++
		}
	}
	res.FFmpegMS = ffMS

	// Sidecar files: same conversion, same bytes.
	dir := filepath.Dir(a.Path)
	entries, _ := os.ReadDir(dir)
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	if fixtureHasSubtitleSidecars(a) {
		sidecars := media.ExternalSubtitleTracks(a.Path, names)
		listed := map[string]bool{}
		for _, tr := range sidecars {
			listed[tr.Name] = true
		}
		// Every declared sidecar must be listed, as the legacy subtitles check requires.
		for _, sc := range a.Sidecars {
			if name := filepath.Base(sc); subtitleSidecarExts[strings.ToLower(filepath.Ext(name))] && !listed[name] {
				diffs = append(diffs, fmt.Sprintf("sidecar %s: expected but go-media did not list it", name))
			}
		}
		for _, tr := range sidecars {
			path := filepath.Join(dir, tr.Name)
			start := time.Now()
			got, gErr := media.SubtitleToWebVTT(path)
			res.GoMediaMS += msSince(start)
			start = time.Now()
			want, ffErr := ffmpegWebVTT(path, "")
			res.FFmpegMS += msSince(start)
			switch {
			case gErr != nil:
				diffs = append(diffs, fmt.Sprintf("sidecar %s: go-media error %v", tr.Name, gErr))
			case ffErr != nil:
				diffs = append(diffs, fmt.Sprintf("sidecar %s: ffmpeg error %v", tr.Name, ffErr))
			case got != want:
				diffs = append(diffs, fmt.Sprintf("sidecar %s: %s", tr.Name, firstDifference(got, want)))
			default:
				matched++
			}
		}
	}
	res.ComparedUnit = "tracks"
	// The row exists because the asset has subtitles, so report the matched
	// count even when it is 0.
	res.Compared = &matched
	res.FieldDiffs = diffs
	switch {
	case len(diffs) > 0 || (matched > 0 && typedUnsupported > 0):
		// Tracks or windows go-media rejected are differences too, so they are
		// listed next to any other difference instead of being hidden by it.
		res.Status = StatusMismatch
		all := append(diffs, unsupported...)
		res.Detail = strings.Join(all, "; ")
		if len(skipped) > 0 {
			res.Detail += " (not compared: " + strings.Join(skipped, "; ") + ")"
		}
		res.FieldDiffs = all
	case matched == 0 && typedUnsupported > 0:
		res.Status = StatusTypedUnsupported
		res.Detail = strings.Join(unsupported, "; ")
	case matched == 0:
		res.Status = StatusSkipped
		res.Detail = "nothing both sides can convert: " + strings.Join(skipped, "; ")
	default:
		res.Status = StatusSupported
		res.Detail = fmt.Sprintf("%d text tracks and sidecars are byte-identical to ffmpeg's WebVTT", matched)
		if len(skipped) > 0 {
			res.Detail += " (not compared: " + strings.Join(skipped, "; ") + ")"
		}
	}
	return res, true
}

// ffmpegWindowWebVTT is go-ffmpeg's ExtractSubtitleWindow command: ffmpeg
// reads the file through a concat manifest with an inpoint and outpoint and
// writes one subtitle stream as WebVTT.
func ffmpegWindowWebVTT(path string, streamIndex int, start, duration float64) (string, error) {
	ffmpeg, err := lookFFmpeg()
	if err != nil {
		return "", err
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	manifest, err := os.CreateTemp("", "gomedia-window-*.ffconcat")
	if err != nil {
		return "", err
	}
	defer os.Remove(manifest.Name())
	_, werr := fmt.Fprintf(manifest, "ffconcat version 1.0\nfile 'file:%s'\ninpoint %.6f\noutpoint %.6f\n",
		strings.ReplaceAll(abs, "'", `'\''`), start, start+duration)
	if cerr := manifest.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		return "", werr
	}
	var stdout, stderr bytes.Buffer
	cmd := exec.Command(ffmpeg, "-hide_banner", "-nostats", "-nostdin", "-v", "error",
		"-copyts", "-f", "concat", "-safe", "0", "-i", manifest.Name(),
		"-ss", "0", "-avoid_negative_ts", "disabled",
		"-map", fmt.Sprintf("0:%d", streamIndex), "-c:s", "webvtt", "-f", "webvtt", "-")
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("ffmpeg window %.3f+%.3f: %w: %s", start, duration, err, strings.TrimSpace(stderr.String()))
	}
	return stdout.String(), nil
}

// webVTTCueStartsSec returns the start of every cue of a WebVTT document.
func webVTTCueStartsSec(vtt string) []float64 {
	var out []float64
	for _, line := range strings.Split(vtt, "\n") {
		from, _, ok := strings.Cut(line, " --> ")
		if !ok {
			continue
		}
		parts := strings.Split(from, ":")
		sec := 0.0
		for _, p := range parts {
			v, err := strconv.ParseFloat(p, 64)
			if err != nil {
				sec = -1
				break
			}
			sec = sec*60 + v
		}
		if sec >= 0 {
			out = append(out, sec)
		}
	}
	return out
}

// subtitleWindows picks windows that exercise the edges of a track: each of
// the first few cues and the last with windows starting exactly at the cue,
// starting inside it (the cue began before the window and must be left out),
// starting just before it, and covering several cues, plus the whole track and
// a window past the end.
func subtitleWindows(starts []float64) [][2]float64 {
	if len(starts) == 0 {
		return nil
	}
	pick := starts
	if len(pick) > 5 {
		pick = append(append([]float64{}, starts[:4]...), starts[len(starts)-1])
	}
	seen := map[[2]float64]bool{}
	var out [][2]float64
	add := func(s, d float64) {
		s = math.Max(0, math.Round(s*1000)/1000)
		w := [2]float64{s, d}
		if !seen[w] {
			seen[w] = true
			out = append(out, w)
		}
	}
	for _, s := range pick {
		add(s, 0.5)
		add(s, 3)
		add(s+0.25, 2)
		add(s-1, 2)
		add(s-0.001, 1)
	}
	last := starts[len(starts)-1]
	add(0, last+10)
	add(last+30, 5)
	return out
}

// checkSubtitleWindow compares media.ExtractEmbeddedSubtitleWindow with
// go-ffmpeg's concat-window ffmpeg command on every embedded text track.
func checkSubtitleWindow(a Asset, ff FFProbeResult, err error) (CheckResult, bool) {
	res := CheckResult{AssetID: a.ID, Check: CheckSubtitleWindow}
	if err != nil {
		res.Status = StatusError
		res.Detail = err.Error()
		return res, true
	}
	hasEmbedded := false
	for _, s := range ff.Streams {
		if s.CodecType == "subtitle" {
			hasEmbedded = true
		}
	}
	if isStillImageAsset(a.ID) || !hasEmbedded {
		return res, false
	}
	f, err := openAsset(a)
	if err != nil {
		res.Status = StatusError
		res.Detail = err.Error()
		return res, true
	}
	pairs, _, skipped, unmatched, err := textSubtitlePairs(a, f, ff)
	if err != nil {
		res.Status = classifyGoErr(err)
		res.goErr = err
		res.Detail = err.Error()
		return res, true
	}
	diffs := append([]string{}, unmatched...)
	var typedUnsupported, matched int
	// unsupported names every window go-media rejected while ffmpeg produced it.
	var unsupported []string
	for _, p := range pairs {
		for _, w := range subtitleWindows(webVTTCueStartsSec(p.ffVTT)) {
			start := time.Now()
			want, ffErr := ffmpegWindowWebVTT(a.Path, p.ffIndex, w[0], w[1])
			res.FFmpegMS += msSince(start)
			if ffErr != nil {
				diffs = append(diffs, fmt.Sprintf("track %d: reference failed: %v", p.ffOrd, ffErr))
				continue
			}
			start = time.Now()
			got, gErr := media.ExtractEmbeddedSubtitleWindow(f, f.Size(), p.goTrack.Index, w[0], w[1])
			res.GoMediaMS += msSince(start)
			switch {
			case errors.Is(gErr, media.ErrUnsupported):
				typedUnsupported++
				unsupported = append(unsupported, fmt.Sprintf("track %d window %.3f+%.3f: %v", p.ffOrd, w[0], w[1], gErr))
				res.goErr = gErr
			case gErr != nil:
				diffs = append(diffs, fmt.Sprintf("track %d window %.3f+%.3f: go-media error %v", p.ffOrd, w[0], w[1], gErr))
			case got != want:
				diffs = append(diffs, fmt.Sprintf("track %d window %.3f+%.3f: %s", p.ffOrd, w[0], w[1], firstDifference(got, want)))
			default:
				matched++
			}
		}
	}
	res.ComparedUnit = "windows"
	res.Compared = &matched
	res.FieldDiffs = diffs
	switch {
	case len(diffs) > 0 || (matched > 0 && typedUnsupported > 0):
		// Tracks or windows go-media rejected are differences too, so they are
		// listed next to any other difference instead of being hidden by it.
		res.Status = StatusMismatch
		all := append(diffs, unsupported...)
		res.Detail = strings.Join(all, "; ")
		if len(skipped) > 0 {
			res.Detail += " (not compared: " + strings.Join(skipped, "; ") + ")"
		}
		res.FieldDiffs = all
	case matched == 0 && typedUnsupported > 0:
		res.Status = StatusTypedUnsupported
		res.Detail = strings.Join(unsupported, "; ")
	case matched == 0:
		res.Status = StatusSkipped
		res.Detail = "no text track both sides can read: " + strings.Join(skipped, "; ")
	default:
		res.Status = StatusSupported
		res.Detail = fmt.Sprintf("%d windows match go-ffmpeg's concat-window extraction", matched)
		if len(skipped) > 0 {
			res.Detail += " (not compared: " + strings.Join(skipped, "; ") + ")"
		}
	}
	return res, true
}
