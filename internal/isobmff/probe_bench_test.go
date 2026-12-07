package isobmff

import (
	"bytes"
	"testing"
)

// BenchmarkOpenFileMetaSampleEntry measures a full OpenFileMeta probe per video
// sample entry and reports ReadAt calls per probe. hvc1 resolves through the
// single-pass payload extraction; apch and dvh1 use the stsd header fallback.
// Compare hvc1 against a build without the HEVC paths (git stash the trak.go
// change) to see the speedup.
func BenchmarkOpenFileMetaSampleEntry(b *testing.B) {
	for _, fc := range []string{"avc1", "hvc1", "hev1", "dvh1", "apch"} {
		data := synthSampleEntryMP4("vide", fc, 1920, 1080, nil)
		b.Run(fc, func(b *testing.B) {
			cr := &readCallCounter{r: bytes.NewReader(data)}
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if _, err := OpenFileMeta(cr, int64(len(data))); err != nil {
					b.Fatal(err)
				}
			}
			b.ReportMetric(float64(cr.n.Load())/float64(b.N), "readat/op")
		})
	}
}
