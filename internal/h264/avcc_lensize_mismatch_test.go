package h264

import (
	"bytes"
	"errors"
	"testing"

	"github.com/abema/go-mp4"
	"github.com/gtsteffaniak/go-media/internal/errs"
	"github.com/gtsteffaniak/go-media/internal/h264/cleanroom/decode"
)

// TestDecodeAVCCFrameMismatchedLengthSize covers Matroska files whose
// CodecPrivate declares 4-byte NAL lengths while every block actually uses
// 3-byte prefixes (ffmpeg accepts these). The decoder must detect the width
// from the sample and decode it like the correctly declared stream.
func TestDecodeAVCCFrameMismatchedLengthSize(t *testing.T) {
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
	want, err := DecodeAVCCFrame(avcc, lenPrefixed(4, slices...), true)
	if err != nil {
		t.Fatal(err)
	}
	got, err := DecodeAVCCFrame(avcc, lenPrefixed(3, slices...), true)
	if err != nil {
		t.Fatalf("sample with 3-byte NAL lengths under a 4-byte avcC: %v", err)
	}
	if !bytes.Equal(got.Y, want.Y) {
		t.Fatal("luma differs from the 4-byte declared sample")
	}
}

func TestInvalidNALUWidthIsCorrupt(t *testing.T) {
	spsRBSP := decode.BaselineSPSRBSP(66, 30, 1, 0, 0, false)
	spsNAL := append([]byte{0x67}, spsRBSP...)
	ppsNAL := append([]byte{0x68}, decode.BaselinePPSRBSP(0, 0, false)...)
	avcc := &mp4.AVCDecoderConfiguration{
		LengthSizeMinusOne:    3,
		SequenceParameterSets: []mp4.AVCParameterSet{{Length: uint16(len(spsNAL)), NALUnit: spsNAL}},
		PictureParameterSets:  []mp4.AVCParameterSet{{Length: uint16(len(ppsNAL)), NALUnit: ppsNAL}},
	}
	_, err := DecodeAVCCFrame(avcc, []byte{0x7f, 0xff, 0xff, 0xff, 0x65}, true)
	if !errors.Is(err, errs.Corrupt) {
		t.Fatalf("err = %v, want errs.Corrupt", err)
	}
}
