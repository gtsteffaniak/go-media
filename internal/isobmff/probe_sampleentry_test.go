package isobmff

import (
	"bytes"
	"encoding/binary"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/abema/go-mp4"
	"github.com/stretchr/testify/require"
)

// TestTrakMetaExtractPathsRegistered guards against listing a sample entry that
// abema/go-mp4 cannot decode. ExtractBoxesWithPayload unmarshals every match, so
// one unregistered type (dvh1, apch, ...) makes the whole probe fail with
// ErrBoxInfoNotFound instead of using the stsd header fallback.
func TestTrakMetaExtractPathsRegistered(t *testing.T) {
	for _, p := range trakMetaExtractPaths() {
		leaf := p[len(p)-1]
		require.Truef(t, leaf.IsSupported(mp4.Context{}),
			"%s has no go-mp4 payload decoder; remove it from trakMetaExtractPaths so the stsd header fallback handles it", leaf)
	}
}

// synthSampleEntryMP4 builds a minimal MP4/MOV with one trak whose stsd holds a
// single sample entry of the given fourCC. Video entries carry w×h in both the
// sample entry and tkhd; audio entries carry no dimensions.
func synthSampleEntryMP4(handler, fourCC string, w, h int, child []byte) []byte {
	entry := make([]byte, 78)
	binary.BigEndian.PutUint16(entry[6:], 1) // data reference index
	if handler == "vide" {
		binary.BigEndian.PutUint16(entry[24:], uint16(w))
		binary.BigEndian.PutUint16(entry[26:], uint16(h))
		binary.BigEndian.PutUint32(entry[28:], 0x00480000)
		binary.BigEndian.PutUint32(entry[32:], 0x00480000)
		binary.BigEndian.PutUint16(entry[40:], 1)
		binary.BigEndian.PutUint16(entry[74:], 0x18)
		binary.BigEndian.PutUint16(entry[76:], 0xFFFF)
	}
	stsd := synthBox("stsd", u32s(0, 1), synthBox(fourCC, entry, child))
	stbl := synthBox("stbl", stsd,
		synthBox("stts", u32s(0, 0)), synthBox("stsc", u32s(0, 0)),
		synthBox("stsz", u32s(0, 0, 0)), synthBox("stco", u32s(0, 0)))
	minf := synthBox("minf", synthBox("vmhd", u32s(1, 0, 0)), stbl)
	mdhd := synthBox("mdhd", u32s(0, 0, 0, 24000, 24000), []byte{0x55, 0xC4, 0, 0})
	hdlr := synthBox("hdlr", u32s(0, 0), []byte(handler), u32s(0, 0, 0), []byte("H\x00"))
	tkhdP := make([]byte, 84)
	tkhdP[3] = 3
	binary.BigEndian.PutUint32(tkhdP[12:], 1)
	binary.BigEndian.PutUint32(tkhdP[20:], 1000)
	binary.BigEndian.PutUint32(tkhdP[76:], uint32(w)<<16)
	binary.BigEndian.PutUint32(tkhdP[80:], uint32(h)<<16)
	trak := synthBox("trak", synthBox("tkhd", tkhdP), synthBox("mdia", mdhd, hdlr, minf))
	mvhdP := make([]byte, 100)
	binary.BigEndian.PutUint32(mvhdP[12:], 1000)
	binary.BigEndian.PutUint32(mvhdP[16:], 1000)
	binary.BigEndian.PutUint32(mvhdP[20:], 0x00010000)
	binary.BigEndian.PutUint16(mvhdP[24:], 0x0100)
	binary.BigEndian.PutUint32(mvhdP[96:], 2)
	ftyp := synthBox("ftyp", []byte("isom"), u32s(0x200), []byte("isom"))
	return append(ftyp, synthBox("moov", synthBox("mvhd", mvhdP), trak)...)
}

// TestOpenFileMetaUndecodableSampleEntries covers sample entries go-mp4 has no
// payload decoder for. They must probe via the stsd header fallback with the
// right codec and dimensions, and must not fail the whole probe.
func TestOpenFileMetaUndecodableSampleEntries(t *testing.T) {
	cases := []struct {
		name, fourCC, codec string
	}{
		{"prores_apch", "apch", "prores"},
		{"prores_apcn", "apcn", "prores"},
		{"prores_apcs", "apcs", "prores"},
		{"prores_apco", "apco", "prores"},
		{"prores_ap4h", "ap4h", "prores"},
		{"prores_ap4x", "ap4x", "prores"},
		{"dolby_vision_dvh1", "dvh1", "hevc"},
		{"dolby_vision_dvhe", "dvhe", "hevc"},
		// Control: a registered entry, resolved through the payload path.
		{"hevc_hvc1", "hvc1", "hevc"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// A child box after the 78-byte entry header, as real dvh1 (dvcC) and
			// hvc1 (hvcC) entries have.
			data := synthSampleEntryMP4("vide", tc.fourCC, 320, 180, synthBox("dvcC", make([]byte, 24)))
			meta, err := OpenFileMeta(bytes.NewReader(data), int64(len(data)))
			require.NoError(t, err)
			streams := meta.Streams()
			require.Len(t, streams, 1)
			require.Equal(t, "video", string(streams[0].Type))
			require.Equal(t, tc.codec, streams[0].Codec)
			require.Equal(t, 320, streams[0].Width)
			require.Equal(t, 180, streams[0].Height)
		})
	}
}

// TestReadTrakMetaUndecodableSampleEntry checks readTrakMeta directly: the
// header fallback reports the sample entry fourCC and takes dimensions from tkhd.
func TestReadTrakMetaUndecodableSampleEntry(t *testing.T) {
	for _, fc := range []string{"apch", "dvh1"} {
		data := synthSampleEntryMP4("vide", fc, 640, 360, nil)
		rs := bytes.NewReader(data)
		traks, err := mp4.ExtractBox(rs, nil, mp4.BoxPath{mp4.BoxTypeMoov(), mp4.BoxTypeTrak()})
		require.NoError(t, err)
		require.Len(t, traks, 1)
		meta, err := readTrakMeta(rs, rs, int64(len(data)), traks[0])
		require.NoError(t, err, fc)
		require.Equal(t, fc, meta.SampleFourCC)
		require.Equal(t, "vide", meta.HandlerType)
		require.Equal(t, 640, meta.Width)
		require.Equal(t, 360, meta.Height)
		require.False(t, errors.Is(err, mp4.ErrBoxInfoNotFound))
	}
}

// TestOpenFileMetaFFmpegSampleEntries probes real ffmpeg output: a ProRes (apch)
// MOV and a Dolby Vision tagged (dvh1) HEVC MP4. Fails without ffmpeg.
func TestOpenFileMetaFFmpegSampleEntries(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Fatalf("ffmpeg is required but not on PATH: %v", err)
	}
	clip := filepath.Join("..", "..", "test", "data", "reference_1080_10s.mp4")
	cases := []struct {
		name, file, codec string
		args              []string
	}{
		{"prores_apch", "prores.mov", "prores",
			[]string{"-c:v", "prores_ks", "-profile:v", "3", "-pix_fmt", "yuv422p10le"}},
		{"dvh1", "dv.mp4", "hevc",
			[]string{"-c:v", "libx265", "-tag:v", "dvh1", "-pix_fmt", "yuv420p", "-x265-params", "log-level=none"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), tc.file)
			args := append([]string{"-y", "-hide_banner", "-loglevel", "error", "-i", clip,
				"-frames:v", "2", "-vf", "scale=320:180"}, tc.args...)
			args = append(args, "-an", path)
			if out, err := exec.Command("ffmpeg", args...).CombinedOutput(); err != nil {
				t.Fatalf("ffmpeg cannot encode fixture %s: %v: %s", tc.name, err, out)
			}
			if _, err := os.Stat(path); err != nil {
				t.Fatalf("ffmpeg wrote no fixture %s: %v", path, err)
			}
			meta, err := OpenFileMeta(openFixture(t, path), fileSize(t, path))
			require.NoError(t, err)
			streams := meta.Streams()
			require.NotEmpty(t, streams)
			require.Equal(t, tc.codec, streams[0].Codec)
			require.Equal(t, 320, streams[0].Width)
			require.Equal(t, 180, streams[0].Height)
		})
	}
}
