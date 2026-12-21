package isobmff

import (
	"bytes"
	"testing"
)

func TestQuickTimeMinfDataHandlerDoesNotOverrideVideoRotation(t *testing.T) {
	quarter := [9]int32{0, -0x10000, 0, 0x10000, 0, 0, 0, 0, 0x40000000}
	for _, tc := range []struct {
		name string
		matrix [9]int32
		want int
	}{
		{"rotated", quarter, 90},
		{"unrotated", identityMatrix, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tkhd := make([]byte, 84)
			tkhd[3] = 3
			copy(tkhd[40:], matrixBytes(tc.matrix))
			hdlr := func(kind string) []byte {
				return synthBox("hdlr", u32s(0, 0), []byte(kind), u32s(0, 0, 0))
			}
			mdia := synthBox("mdia",
				synthBox("mdhd", u32s(0, 0, 0, 1000, 1000), u32s(0)),
				hdlr("vide"),
				synthBox("minf", hdlr("url "), synthBox("stbl")),
			)
			data := synthBox("moov", synthBox("trak", synthBox("tkhd", tkhd), mdia))
			rotation, ok := VideoRotation(bytes.NewReader(data), int64(len(data)))
			if !ok || rotation != tc.want {
				t.Fatalf("VideoRotation = (%d, %v), want (%d, true)", rotation, ok, tc.want)
			}
		})
	}
}

func TestQuickTimeMinfHandlerWithoutMediaHandlerIsNotVideo(t *testing.T) {
	mdia := synthBox("mdia", synthBox("minf", synthBox("hdlr", u32s(0, 0), []byte("vide"), u32s(0, 0, 0))))
	data := synthBox("moov", synthBox("trak", mdia))
	if rot, ok := VideoRotation(bytes.NewReader(data), int64(len(data))); ok {
		t.Fatalf("VideoRotation = (%d, true), want no video handler", rot)
	}
}
