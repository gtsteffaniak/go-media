package hevcdecode_test

import (
	"testing"

	"github.com/gtsteffaniak/go-media/internal/hevcdecode"
)

func TestParseHVCCInvalid(t *testing.T) {
	if _, err := hevcdecode.ParseHVCCRecord(nil); err == nil {
		t.Fatal("want error")
	}
}

func TestParseHVCCAllowsEmptyParameterSets(t *testing.T) {
	b := make([]byte, 23)
	b[0] = 1
	b[21] = 3 // lengthSizeMinusOne = 3 -> 4-byte NAL length
	b[22] = 0 // numOfArrays = 0: parameter sets are carried in-band
	cfg, err := hevcdecode.ParseHVCCRecord(b)
	if err != nil {
		t.Fatalf("empty hvcC parameter-set list should parse: %v", err)
	}
	if cfg.LengthSize != 4 || len(cfg.ParamSets) != 0 {
		t.Fatalf("got LengthSize=%d ParamSets=%d, want 4 and 0", cfg.LengthSize, len(cfg.ParamSets))
	}
}
