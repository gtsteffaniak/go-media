package matroska

import (
	"github.com/gtsteffaniak/go-media/internal/vp9decode"
)

// VP9PictureAtSeek demuxes and decodes the VP9 frame at seekPercent without RGB conversion.
// With exact false it returns the keyframe at or before the seek time.
func VP9PictureAtSeek(r interface {
	ReadAt([]byte, int64) (int, error)
}, size int64, h *Header, seekPercent float64, exact bool) (*vp9decode.Picture, error) {
	if h == nil || !h.HasDuration() {
		return nil, nil
	}
	if seekPercent <= 0 {
		seekPercent = 10
	}
	targetMs := int64(float64(h.durationMs()) * seekPercent / 100.0)
	frames, err := collectVP9FramesForSeek(r, size, h.timecodeScale(), targetMs, !exact)
	if err != nil || len(frames) == 0 {
		return nil, err
	}
	pic, err := decodeVP9SeekPicture(frames, targetMs, exact)
	if err == nil && pic == nil && !exact {
		// The keyframe alone showed nothing (an invisible keyframe shown by
		// a later frame): decode the full window from it instead.
		frames, err = collectVP9FramesForSeek(r, size, h.timecodeScale(), targetMs, false)
		if err != nil || len(frames) == 0 {
			return nil, err
		}
		return decodeVP9SeekPicture(frames, targetMs, exact)
	}
	return pic, err
}

func collectVP9FramesForSeek(r interface {
	ReadAt([]byte, int64) (int, error)
}, size int64, scale uint64, targetMs int64, keyOnly bool) ([]videoFrame, error) {
	ix, err := indexSegment(r, size)
	if err != nil {
		return nil, err
	}
	track, _, ok := videoTrackNumber(ix.tracks, "V_VP9")
	if !ok {
		return nil, nil
	}
	return collectSeekFrames(r, ix, track, scale, targetMs, true, keyOnly)
}

func decodeVP9SeekPicture(frames []videoFrame, targetMs int64, exact bool) (*vp9decode.Picture, error) {
	if len(frames) == 0 {
		return nil, nil
	}
	start := 0
	for i, f := range frames {
		if f.keyframe && f.timestampMs <= targetMs {
			start = i
		}
	}
	if !exact {
		// Keyframe mode: stop at the keyframe instead of decoding forward.
		targetMs = frames[start].timestampMs
	}
	dec := vp9decode.NewFrameDecoder()
	defer dec.Close()
	var last *vp9decode.Picture
	for i := start; i < len(frames); i++ {
		pic, err := dec.DecodeFramePicture(frames[i].payload)
		if err != nil {
			if last != nil {
				last.Release()
			}
			return nil, err
		}
		if pic != nil {
			if last != nil {
				last.Release()
			}
			last = pic
		}
		if frames[i].timestampMs >= targetMs && last != nil {
			return last, nil
		}
	}
	return last, nil
}
