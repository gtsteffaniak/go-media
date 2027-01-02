package matroska

import (
	"io"

	"github.com/abema/go-mp4"
	"github.com/gtsteffaniak/go-media/internal/errs"
	"github.com/gtsteffaniak/go-media/internal/h264"
)

// CodecAVC is the Matroska CodecID for H.264 video. CodecPrivate holds an
// AVCDecoderConfigurationRecord (avcC), as in MP4.
const CodecAVC = "V_MPEG4/ISO/AVC"

// H264Keyframe is the H.264 keyframe block picked for a seek target.
type H264Keyframe struct {
	// Sample is the block payload: length-prefixed NAL units (avcC framing).
	Sample []byte
	// AVCC is the parsed CodecPrivate, or nil when the track has none
	// (parameter sets must then be in band).
	AVCC *mp4.AVCDecoderConfiguration
	// TimeMs is the block timestamp (presentation time) in milliseconds.
	TimeMs int64
}

// H264KeyframeAtSeek returns the H.264 keyframe block at or before
// seekPercent of the file duration (the first keyframe after it when none
// precede it), found through Cues when present. Keyframes are blocks with the
// SimpleBlock keyframe flag (or BlockGroups without a ReferenceBlock); muxers
// set it on IDR and open-GOP recovery pictures alike. It returns (nil, nil)
// when the file has no H.264 video track. h must come from ProbeHeader on the
// same reader.
func H264KeyframeAtSeek(r io.ReaderAt, size int64, h *Header, seekPercent float64) (*H264Keyframe, error) {
	if h == nil || !h.HasDuration() {
		return nil, errs.Unsup("thumbnail", "matroska: no duration, seek impossible")
	}
	if seekPercent <= 0 {
		seekPercent = 10
	}
	targetMs := int64(float64(h.durationMs()) * seekPercent / 100.0)
	ix, err := indexSegment(r, size)
	if err != nil {
		return nil, mpeg4ThumbErr(err)
	}
	track, _, ok := videoTrackNumber(ix.tracks, CodecAVC)
	if !ok {
		return nil, nil
	}
	var config []byte
	for i, t := range ix.tracks {
		n := t.TrackNumber
		if n == 0 {
			n = uint64(i + 1)
		}
		if n == track {
			config = t.CodecPrivate
			break
		}
	}
	avcc := h264.ParseAVCConfigRecord(config)
	scale := h.timecodeScale()
	accept := func(sample []byte) bool { return h264.IsKeyframeSample(avcc, sample) }
	if kf := cueClusterKeyframe(r, ix, track, scale, targetMs, avcc); kf != nil {
		return kf, nil
	}
	if pos, ok := cuesClusterPos(r, ix, track, msToTicks(targetMs, scale)); ok {
		cueOff := ix.segStart + int64(pos)
		if prev, ok := previousClusterStart(r, ix, cueOff); ok {
			if pick, ms, err := scanKeyframesWithWindow(r, ix, prev, track, scale, targetMs, "H.264", accept); err == nil && pick != nil {
				return &H264Keyframe{Sample: pick, AVCC: avcc, TimeMs: ms}, nil
			}
		}
	}
	pick, ms, err := keyframeAtSeek(r, ix, track, scale, targetMs, "H.264", accept)
	if err != nil {
		return nil, mpeg4ThumbErr(err)
	}
	if pick == nil {
		return nil, errs.Unsup("thumbnail", "matroska: no H.264 keyframe found")
	}
	return &H264Keyframe{Sample: pick, AVCC: avcc, TimeMs: ms}, nil
}

// cueClusterKeyframe checks the first video block of the cue cluster by NAL
// content, so a cue that points at a misflagged intra-less block is rejected
// and real keyframes with the SimpleBlock keyframe flag cleared are accepted.
func cueClusterKeyframe(r io.ReaderAt, ix *segmentIndex, track uint64, scale uint64, targetMs int64, avcc *mp4.AVCDecoderConfiguration) *H264Keyframe {
	pos, ok := cuesClusterPos(r, ix, track, msToTicks(targetMs, scale))
	if !ok {
		return nil
	}
	off := ix.segStart + int64(pos)
	if off < 0 || off >= ix.segEnd {
		return nil
	}
	if id, _, _, err := readElementHeader(r, off, ix.segEnd); err != nil || id != idCluster {
		return nil
	}
	w := clusterWalker{r: r, segEnd: ix.segEnd, off: off}
	for {
		bi, err := w.next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return nil
		}
		if bi.track != track {
			continue
		}
		if bi.payloadLen <= 0 || bi.payloadLen > maxCollectBytes {
			return nil
		}
		tsMs := timecodeTicksToMs(bi.timecode, scale)
		if tsMs > targetMs {
			return nil
		}
		frames, err := readFrames(r, bi)
		if err != nil || len(frames) == 0 || len(frames[0]) == 0 {
			return nil
		}
		if !h264.IsKeyframeSample(avcc, frames[0]) {
			return nil
		}
		return &H264Keyframe{Sample: frames[0], AVCC: avcc, TimeMs: tsMs}
	}
}

// scanWindowReader caches a chunk of the file so the keyframe content scan
// reads block headers and payloads from memory instead of a Range request per
// field.
type scanWindowReader struct {
	r     io.ReaderAt
	size  int64
	chunk int
	base  int64
	buf   []byte
}

func (w *scanWindowReader) ReadAt(p []byte, off int64) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if off < 0 {
		return 0, io.ErrUnexpectedEOF
	}
	if w.size > 0 {
		if off >= w.size {
			return 0, io.EOF
		}
		if off+int64(len(p)) > w.size {
			p = p[:w.size-off]
		}
	}
	if w.buf != nil && off >= w.base && off+int64(len(p)) <= w.base+int64(len(w.buf)) {
		copy(p, w.buf[off-w.base:])
		return len(p), nil
	}
	chunk := w.chunk
	if chunk <= 0 {
		chunk = 1 << 20
	}
	n := int64(len(p))
	if n < int64(chunk) {
		n = int64(chunk)
	}
	if w.size > 0 && off+n > w.size {
		n = w.size - off
	}
	buf := make([]byte, int(n))
	m, err := w.r.ReadAt(buf, off)
	if m == 0 && err != nil {
		return 0, err
	}
	w.base = off
	w.buf = buf[:m]
	if m < len(p) {
		if err == nil {
			err = io.ErrUnexpectedEOF
		}
		return m, err
	}
	copy(p, w.buf)
	return len(p), nil
}

// previousClusterStart finds the Cluster element that ends at before by
// scanning backwards for the Cluster ID and validating its EBML size.
func previousClusterStart(r io.ReaderAt, ix *segmentIndex, before int64) (int64, bool) {
	if before <= ix.firstCluster {
		return 0, false
	}
	const maxBack = 4 << 20
	for span := int64(512 << 10); ; span *= 2 {
		if span > maxBack {
			span = maxBack
		}
		start := before - span
		if start < ix.firstCluster {
			start = ix.firstCluster
		}
		buf := make([]byte, int(before-start))
		n, err := r.ReadAt(buf, start)
		if err != nil && n == 0 {
			return 0, false
		}
		buf = buf[:n]
		for i := len(buf) - 4; i >= 0; i-- {
			if buf[i] != 0x1f || buf[i+1] != 0x43 || buf[i+2] != 0xb6 || buf[i+3] != 0x75 {
				continue
			}
			id, hdrLen, dataSize, ok := bufElem(buf[i:])
			if ok && id == idCluster && dataSize > 0 && int64(i+hdrLen+dataSize) == int64(len(buf)) {
				return start + int64(i), true
			}
		}
		if span == maxBack || start == ix.firstCluster {
			return 0, false
		}
	}
}

// scanKeyframesWithWindow walks blocks from start through a cached window and
// picks the keyframe by NAL content, ignoring SimpleBlock keyframe flags.
func scanKeyframesWithWindow(r io.ReaderAt, ix *segmentIndex, start int64, track uint64, scale uint64, targetMs int64, codec string, accept func([]byte) bool) ([]byte, int64, error) {
	wr := &scanWindowReader{r: r, size: ix.segEnd}
	w := clusterWalker{r: wr, segEnd: ix.segEnd, off: start}
	var pick []byte
	var pickMs int64
	for {
		bi, err := w.next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, 0, err
		}
		if bi.track != track || bi.payloadLen <= 0 {
			continue
		}
		tsMs := timecodeTicksToMs(bi.timecode, scale)
		if tsMs > targetMs && pick != nil {
			break
		}
		if bi.payloadLen > maxCollectBytes {
			return nil, 0, errs.Unsup("matroska", codec+" keyframe too large")
		}
		frames, err := readFrames(wr, bi)
		if err != nil {
			return nil, 0, err
		}
		if len(frames) == 0 || len(frames[0]) == 0 {
			continue
		}
		if accept != nil && !accept(frames[0]) {
			continue
		}
		pick, pickMs = frames[0], tsMs
		if tsMs > targetMs {
			break
		}
	}
	return pick, pickMs, nil
}
