package main

import (
	"errors"
	"fmt"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gtsteffaniak/go-media/pkg/media"
)

// ffprobeKeyframeTimes lists the pts_time of the key packets of the video
// stream with absolute index streamIndex:
// `ffprobe -select_streams <streamIndex> -show_entries packet=pts_time,flags`
// filtered to packets whose flags contain K. Times are ascending, without
// duplicates, and without negative values (what media.KeyframeTimes documents
// as its counterpart).
func ffprobeKeyframeTimes(path string, streamIndex int) ([]float64, error) {
	ffprobe, err := lookFFprobe()
	if err != nil {
		return nil, err
	}
	out, err := exec.Command(ffprobe, "-v", "error", "-select_streams", strconv.Itoa(streamIndex),
		"-show_entries", "packet=pts_time,flags", "-of", "csv=p=0", path).Output()
	if err != nil {
		return nil, fmt.Errorf("ffprobe packets: %w", err)
	}
	var times []float64
	for _, line := range strings.Split(string(out), "\n") {
		ts, flags, ok := strings.Cut(strings.TrimSpace(line), ",")
		if !ok || !strings.Contains(flags, "K") {
			continue
		}
		v, err := strconv.ParseFloat(ts, 64)
		if err != nil || v < 0 {
			continue
		}
		times = append(times, v)
	}
	sort.Float64s(times)
	out2 := times[:0]
	for i, v := range times {
		if i == 0 || v > out2[len(out2)-1]+1e-9 {
			out2 = append(out2, v)
		}
	}
	return out2, nil
}

// keyframeToleranceSec is how far two keyframe times may differ: ffprobe prints
// six decimals and go-media rounds a timescale tick, so 1 ms is generous.
const keyframeToleranceSec = 0.001

// diffKeyframeTimes compares go-media's list with ffprobe's key packets. The
// documented contract is that go-media never lists a keyframe the container
// does not mark, so it must be a subset of ffprobe's list, and any keyframe it
// leaves out is reported.
func diffKeyframeTimes(got, want []float64) (diffs []string, matched int) {
	var extra, missing []float64
	j := 0
	for _, g := range got {
		for j < len(want) && want[j] < g-keyframeToleranceSec {
			missing = append(missing, want[j])
			j++
		}
		if j < len(want) && absf(want[j]-g) <= keyframeToleranceSec {
			matched++
			j++
			continue
		}
		extra = append(extra, g)
	}
	missing = append(missing, want[min(j, len(want)):]...)
	if len(extra) > 0 {
		diffs = append(diffs, fmt.Sprintf("%d keyframes go-media lists that ffprobe does not flag (first at %.3fs)", len(extra), extra[0]))
	}
	if len(missing) > 0 {
		diffs = append(diffs, fmt.Sprintf("%d keyframes ffprobe flags that go-media omits (first at %.3fs)", len(missing), missing[0]))
	}
	return diffs, matched
}

func absf(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}

// isNoKeyframesErr reports whether err is media.KeyframeTimes saying the video
// track has no keyframe at a nonnegative time, rather than an unsupported
// container or feature.
func isNoKeyframesErr(err error) bool {
	var u *media.UnsupportedError
	return errors.As(err, &u) && u.Op == "keyframe times" && u.Reason == "no keyframes"
}

// checkKeyframes compares media.KeyframeTimes with ffprobe's key packets for
// every asset that has a video stream.
func checkKeyframes(a Asset, ff FFProbeResult, err error) (CheckResult, bool) {
	res := CheckResult{AssetID: a.ID, Check: CheckKeyframes, ComparedUnit: "keyframes"}
	if isStillImageAsset(a.ID) {
		return res, false
	}
	if err != nil {
		res.Status = StatusError
		res.Detail = err.Error()
		return res, true
	}
	// The reference is the first video stream that is not an attached
	// picture, by absolute stream index. ffprobe's v:0 can be cover art
	// (an MP4 covr item that sits before the video trak in moov), while
	// go-media reads the first real video trak.
	videoIndex := -1
	for _, s := range ff.Streams {
		if s.CodecType == "video" && s.AttachedPic == 0 {
			videoIndex = s.Index
			break
		}
	}
	if videoIndex < 0 {
		return res, false
	}
	f, err := openAsset(a)
	if err != nil {
		res.Status = StatusError
		res.Detail = err.Error()
		return res, true
	}
	start := time.Now()
	got, gErr := media.KeyframeTimes(f, f.Size())
	res.GoMediaMS = msSince(start)
	start = time.Now()
	want, err := ffprobeKeyframeTimes(a.Path, videoIndex)
	res.FFmpegMS = msSince(start)
	if err != nil {
		res.Status = StatusError
		res.Detail = err.Error()
		return res, true
	}
	if gErr != nil {
		res.goErr = gErr
		res.Detail = gErr.Error()
		switch {
		case !errors.Is(gErr, media.ErrUnsupported):
			res.Status = StatusError
		case isNoKeyframesErr(gErr) && len(want) == 0:
			// A supported container whose video track has no keyframe at a
			// nonnegative time, and ffprobe flags none either.
			res.Status = StatusSkipped
			res.Detail = gErr.Error() + "; ffprobe reports no key packets"
		case isNoKeyframesErr(gErr):
			// go-media found no keyframes but ffprobe flags some.
			res.Status = StatusMismatch
			res.Detail = fmt.Sprintf("%v, but ffprobe flags %d key packets (first at %.3fs)", gErr, len(want), want[0])
			res.FieldDiffs = []string{res.Detail}
		default:
			res.Status = StatusTypedUnsupported
		}
		return res, true
	}
	diffs, matched := diffKeyframeTimes(got, want)
	res.Compared = &matched
	res.FieldDiffs = diffs
	if len(diffs) > 0 {
		res.Status = StatusMismatch
		res.Detail = strings.Join(diffs, "; ")
		return res, true
	}
	if len(want) == 0 {
		res.Status = StatusSkipped
		res.Detail = "ffprobe reports no key packets"
		return res, true
	}
	res.Status = StatusSupported
	res.Detail = fmt.Sprintf("%d keyframe times match ffprobe's key packets", matched)
	return res, true
}
