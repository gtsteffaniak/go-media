package matroska

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func avcLengthPrefixed(nals ...[]byte) []byte {
	var out []byte
	for _, nal := range nals {
		var h [4]byte
		binary.BigEndian.PutUint32(h[:], uint32(len(nal)))
		out = append(out, h[:]...)
		out = append(out, nal...)
	}
	return out
}

// TestH264KeyframeSkipsMisflaggedNonIntraBlock covers Matroska files whose
// muxer set the SimpleBlock keyframe flag on a P picture. The seek must skip
// that block and pick the nearest preceding decodable keyframe instead.
func TestH264KeyframeSkipsMisflaggedNonIntraBlock(t *testing.T) {
	avcc := []byte{1, 0x42, 0xc0, 0x1e, 0xff, 0xe0, 0x00}
	idr0 := avcLengthPrefixed([]byte{0x65, 0x88, 0x84, 0x01})
	// Real slice header bytes: first_mb=0, slice_type=5 (P).
	p100 := avcLengthPrefixed([]byte{0x41, 0x9a, 0x23, 0x36, 0x2a, 0x73, 0xff})
	idr900 := avcLengthPrefixed([]byte{0x65, 0x88, 0x84, 0x21})
	body := append(infoTest(1_000_000, 1000), videoTrackTest(CodecAVC, ebmlElem(idCodecPrivate, avcc))...)
	cluster := ebmlElem(idClusterTest,
		u64Elem(idTimecodeTest, 0),
		simpleBlock(1, 0, true, idr0),
		simpleBlock(1, 100, true, p100), // wrongly flagged as keyframe
		simpleBlock(1, 900, true, idr900),
	)
	data := append(ebmlHeaderTest(), ebmlElem(idSegmentTest, append(body, cluster...))...)
	r := bytes.NewReader(data)
	hdr, err := ProbeHeader(r, int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		pct       float64
		wantMs    int64
		wantFirst byte
	}{
		{20, 0, 0x65},   // target 200ms: skip P@100, keep IDR@0
		{95, 900, 0x65}, // target 950ms: skip P@100, pick IDR@900
	}
	for _, c := range cases {
		kf, err := H264KeyframeAtSeek(r, int64(len(data)), hdr, c.pct)
		if err != nil {
			t.Fatalf("pct %v: %v", c.pct, err)
		}
		if kf == nil {
			t.Fatalf("pct %v: nil keyframe", c.pct)
		}
		if kf.TimeMs != c.wantMs {
			t.Errorf("pct %v: TimeMs = %d, want %d", c.pct, kf.TimeMs, c.wantMs)
		}
		if len(kf.Sample) < 5 || kf.Sample[4] != 0x41 && kf.Sample[4] != 0x65 {
			t.Fatalf("pct %v: unexpected sample %x", c.pct, kf.Sample)
		}
		if kf.Sample[4] != c.wantFirst {
			t.Errorf("pct %v: NAL header = %#x, want %#x", c.pct, kf.Sample[4], c.wantFirst)
		}
	}
}

// TestH264KeyframeCueClusterUnflaggedKeyframe covers muxers that clear the
// SimpleBlock keyframe flag on real IDR frames: the cue cluster's first video
// block must be recognized from its NAL content.
func TestH264KeyframeCueClusterUnflaggedKeyframe(t *testing.T) {
	avcc := []byte{1, 0x42, 0xc0, 0x1e, 0xff, 0xe0, 0x00}
	idr := avcLengthPrefixed([]byte{0x65, 0x88, 0x84, 0x01})
	p := avcLengthPrefixed([]byte{0x41, 0x9a, 0x23, 0x36, 0x2a})
	info := infoTest(1_000_000, 1000)
	tracks := videoTrackTest(CodecAVC, ebmlElem(idCodecPrivate, avcc))
	var zeroPos [8]byte
	cues := ebmlElem(idCues, ebmlElem(idCuePoint,
		u64Elem(idCueTime, 0),
		ebmlElem(idCueTrackPositions,
			u64Elem(idCueTrack, 1),
			ebmlElem(idCueClusterPos, zeroPos[:]))))
	clusterPos := uint64(len(info) + len(tracks) + len(cues))
	var posBytes [8]byte
	binary.BigEndian.PutUint64(posBytes[:], clusterPos)
	// Rebuild cues with the resolved cluster position (same width).
	cues = ebmlElem(idCues, ebmlElem(idCuePoint,
		u64Elem(idCueTime, 0),
		ebmlElem(idCueTrackPositions,
			u64Elem(idCueTrack, 1),
			ebmlElem(idCueClusterPos, posBytes[:]))))
	cluster := ebmlElem(idClusterTest,
		u64Elem(idTimecodeTest, 0),
		simpleBlock(1, 0, false, idr), // keyframe flag missing on purpose
		simpleBlock(1, 500, false, p),
	)
	body := append([]byte(nil), info...)
	body = append(body, tracks...)
	body = append(body, cues...)
	body = append(body, cluster...)
	data := append(ebmlHeaderTest(), ebmlElem(idSegmentTest, body)...)
	r := bytes.NewReader(data)
	hdr, err := ProbeHeader(r, int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	kf, err := H264KeyframeAtSeek(r, int64(len(data)), hdr, 60)
	if err != nil {
		t.Fatal(err)
	}
	if kf == nil || kf.TimeMs != 0 || len(kf.Sample) < 5 || kf.Sample[4] != 0x65 {
		t.Fatalf("keyframe = %+v, want unflagged IDR at 0ms", kf)
	}
}

// TestH264KeyframeMisflaggedCueFallsBackToPreviousCluster reproduces files
// where Cues point at a cluster whose flagged "keyframe" is actually a P
// slice, while the real IDR sits unflagged in the preceding cluster.
func TestH264KeyframeMisflaggedCueFallsBackToPreviousCluster(t *testing.T) {
	avcc := []byte{1, 0x42, 0xc0, 0x1e, 0xff, 0xe0, 0x00}
	idr := avcLengthPrefixed([]byte{0x65, 0x88, 0x84, 0x01})
	p := avcLengthPrefixed([]byte{0x41, 0x9a, 0x23, 0x36, 0x2a})
	info := infoTest(1_000_000, 1000)
	tracks := videoTrackTest(CodecAVC, ebmlElem(idCodecPrivate, avcc))
	cluster1 := ebmlElem(idClusterTest,
		u64Elem(idTimecodeTest, 0),
		simpleBlock(1, 0, false, idr), // real IDR, flag cleared
	)
	cluster2 := ebmlElem(idClusterTest,
		u64Elem(idTimecodeTest, 200),
		simpleBlock(1, 0, true, p), // misflagged P at the cue
	)
	var zeroPos [8]byte
	cues := ebmlElem(idCues, ebmlElem(idCuePoint,
		u64Elem(idCueTime, 200),
		ebmlElem(idCueTrackPositions,
			u64Elem(idCueTrack, 1),
			ebmlElem(idCueClusterPos, zeroPos[:]))))
	cluster2Pos := uint64(len(info) + len(tracks) + len(cues) + len(cluster1))
	var posBytes [8]byte
	binary.BigEndian.PutUint64(posBytes[:], cluster2Pos)
	cues = ebmlElem(idCues, ebmlElem(idCuePoint,
		u64Elem(idCueTime, 200),
		ebmlElem(idCueTrackPositions,
			u64Elem(idCueTrack, 1),
			ebmlElem(idCueClusterPos, posBytes[:]))))
	body := append([]byte(nil), info...)
	body = append(body, tracks...)
	body = append(body, cues...)
	body = append(body, cluster1...)
	body = append(body, cluster2...)
	data := append(ebmlHeaderTest(), ebmlElem(idSegmentTest, body)...)
	r := bytes.NewReader(data)
	hdr, err := ProbeHeader(r, int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	kf, err := H264KeyframeAtSeek(r, int64(len(data)), hdr, 50)
	if err != nil {
		t.Fatal(err)
	}
	if kf == nil || kf.TimeMs != 0 || len(kf.Sample) < 5 || kf.Sample[4] != 0x65 {
		t.Fatalf("keyframe = %+v, want IDR from the preceding cluster at 0ms", kf)
	}
}
