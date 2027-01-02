package h264

import "testing"

func TestIsKeyframeSample(t *testing.T) {
	prefixed := func(nal ...byte) []byte {
		out := make([]byte, 4+len(nal))
		out[3] = byte(len(nal))
		copy(out[4:], nal)
		return out
	}
	if !IsKeyframeSample(nil, prefixed(0x65, 0x88, 0x84, 0x01)) {
		t.Error("IDR sample rejected")
	}
	// first_mb=0, slice_type=5 (P): not a startable keyframe.
	if IsKeyframeSample(nil, prefixed(0x41, 0x9a, 0x23, 0x36, 0x2a)) {
		t.Error("P slice accepted as keyframe")
	}
	// Non-IDR I slice (open GOP): first_mb=0, slice_type=2.
	if !IsKeyframeSample(nil, prefixed(0x41, 0xb0, 0x00)) {
		t.Error("open-GOP intra sample rejected")
	}
}
