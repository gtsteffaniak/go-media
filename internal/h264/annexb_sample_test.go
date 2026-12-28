package h264

import (
	"bytes"
	"testing"

	"github.com/abema/go-mp4"
	"github.com/gtsteffaniak/go-media/internal/h264/cleanroom/decode"
)

// TestDecodeAVCCFrameAnnexBSample checks that a keyframe whose Matroska
// sample uses Annex-B start codes (instead of the avcC length-prefixed form)
// still decodes, matching the AVCC sample of the same picture. Malformed
// muxers write H.264 blocks this way; ffmpeg accepts both framings.
func TestDecodeAVCCFrameAnnexBSample(t *testing.T) {
	spsRBSP := decode.BaselineSPSRBSP(66, 30, 1, 0, 0, false)
	sps, err := decode.ParseSPS(spsRBSP)
	if err != nil {
		t.Fatal(err)
	}
	spsNAL := append([]byte{0x67}, spsRBSP...)
	ppsNAL := append([]byte{0x68}, decode.BaselinePPSRBSP(0, 0, false)...)
	slices := [][]byte{
		append([]byte{0x65}, decode.BuildIPCMSliceRBSPRange(sps, 0, 0, 1, 0x40, false, 0)...),
		append([]byte{0x65}, decode.BuildIPCMSliceRBSPRange(sps, 0, 1, 1, 0x80, false, 0)...),
	}
	avcc := &mp4.AVCDecoderConfiguration{
		LengthSizeMinusOne:    3,
		SequenceParameterSets: []mp4.AVCParameterSet{{Length: uint16(len(spsNAL)), NALUnit: spsNAL}},
		PictureParameterSets:  []mp4.AVCParameterSet{{Length: uint16(len(ppsNAL)), NALUnit: ppsNAL}},
	}
	wantFR, err := DecodeAVCCFrame(avcc, lenPrefixed(4, slices...), true)
	if err != nil {
		t.Fatal(err)
	}
	var annexB []byte
	for _, n := range [][]byte{spsNAL, ppsNAL, slices[0], slices[1]} {
		annexB = append(annexB, 0, 0, 0, 1)
		annexB = append(annexB, n...)
	}
	if validAVCC(annexB, 4) {
		t.Fatal("Annex-B fixture unexpectedly parses as valid AVCC")
	}
	gotFR, err := DecodeAVCCFrame(avcc, annexB, true)
	if err != nil {
		t.Fatalf("Annex-B sample: %v", err)
	}
	if !bytes.Equal(gotFR.Y, wantFR.Y) {
		t.Fatal("Annex-B decode luma differs from AVCC decode")
	}
}
