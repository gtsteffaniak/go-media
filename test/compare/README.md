# Comparison harness

Developer tooling (not part of the library API) that:

1. Copies the checked-in reference clip `test/data/reference_1080_10s.mp4` (SHA-256 pinned in `cmd/gomedia-compare/seed.go`) plus other pinned fixtures (WMV3, HEIC — see `seed.go` header)
2. Generates the rest of the format matrix with ffmpeg into `cmd/gomedia-compare/.assets/` (**gitignored**; do not commit repo-root `.assets/`)
3. Runs go-media vs ffprobe/ffmpeg for duration, probe, tags, artwork, lyrics, subtitles, and thumbnails (the diff gate below covers tags, artwork, lyrics, and subtitles)
4. Writes a static dashboard to `report_site/` (`data/report.json` + HTML)

```bash
# from repository root — uses ffmpeg on PATH when available (e.g. Homebrew)
make compare

# subset (only the selected assets; missing generated fixtures are built, existing ones reused)
make compare assets=heic
make compare COMPARE_ASSETS=heic_jpeg_thumb,mp4_h264
# rebuild every generated fixture (not AV1) while filtering checks: COMPARE_GENERATE=1 make compare assets=heic

# CI gate (pinned ffmpeg 9.0.2 on Linux)
make ffmpeg
make compare-gate
```

- **Gate manifest:** `expectations.json` — each case's `expect` (`supported`, `typed_unsupported`, or `skipped`) must match the status in `report_site/data/report.json`. `make compare-gate` sets `COMPARE_GATE=1`; `COMPARE_GATE_TEST=1 go test ./test/compare/` runs the same gate through `go test`. Cases may set `"goarch": "arm64"` or `"amd64"` so timing expectations differ by platform (e.g. H.264 Baseline CAVLC).

### Diff gate: tags, artwork, lyrics, subtitles, keyframes

Each asset also gets diff checks against ffprobe/ffmpeg output (`cmd/gomedia-compare/diffchecks.go`, `diffgate.go`):

| Check | go-media | Reference | Compared |
|-------|----------|-----------|----------|
| `tags` | `media.ReadTags` | ffprobe format tags (stream tags merged, format wins) | title, artist, album, genre, year, track |
| `artwork` | `HasArtwork`, `EmbeddedArtwork` | ffprobe `attached_pic` stream | presence and decoded size |
| `lyrics` | `LyricsFromReader`, `LyricsSidecar` | ffprobe `lyrics` tag; sibling `.lrc` file | lyrics text |
| `subtitles` | `ListSubtitleTracks`, `ExtractEmbeddedSubtitle`, `ExternalSubtitleTracks` | ffprobe subtitle streams; ffmpeg WebVTT conversion | codec, language, WebVTT cue count; sidecar file set by base name |
| `subtitle_extract` | `ExtractEmbeddedSubtitle`, `ExternalSubtitleTracks` + `SubtitleToWebVTT` | `ffmpeg -map 0:s:N -f webvtt` (sidecars: converted file) | full WebVTT text, byte for byte, for every text track ffmpeg can convert to WebVTT; bitmap tracks and tracks without a reference decoder are not compared |
| `subtitle_window` | `ExtractEmbeddedSubtitleWindow` | go-ffmpeg's `ExtractSubtitleWindow` command (ffconcat inpoint/outpoint, `-copyts`, WebVTT) | window WebVTT text, byte for byte, for windows starting on, inside and just before cues |
| `keyframes` | `KeyframeTimes` | `ffprobe -select_streams <index>` key packets (`K` flag) of the first video stream that is not an attached picture | every go-media keyframe is a key packet within 1 ms; every key packet is listed |

The last three have their own **Subtitles** and **Keyframes** tabs in the report site.

Statuses: **supported** means no differences; **mismatch** lists the differences and fails the gate; **skipped** means the fixture has no such data (encoder and brand tags do not count for `tags`); **typed_unsupported** is for a go-media `ErrUnsupported` that the manifest expects. Cue counts are skipped when the pinned ffmpeg has no decoder for a track (for example TTML `stpp` in `mp4_embedded_subs`).

The gate has no Matroska or WebM tag fixtures, so MKV/WebM tags are not compared yet.
- **Thumbnail timing gate:** every `thumbnail_large` / `thumbnail_small` case with `expect: supported` must stay within the regression cap in `expectations.json` → `timingGate.defaultMaxRegressionFraction` (currently **50%** slower than ffmpeg 9.0.2) on the **production build** (`CGO_ENABLED=0` + `-pgo=default.pgo`, report **tier 2 `purego_pgo`**). Tier 1 (no PGO) and tier 3 (+`GOEXPERIMENT=simd`) are diagnostic only. Cases marked `typed_unsupported` must return `ErrUnsupported` / `ErrUnsupportedProfile` and are never just asserted: the harness re-runs a rejected profile with the restriction lifted and labels the row `functionality:` (cannot decode or fails quality) or `performance:` (decodes but misses the gate), and fails with "enable it" if a gated profile starts to pass. See `docs/PROFILING.md`, `make pgo`, `make check-pgo`.
- **Skip reasons:** N/A checks set `detail` in the report (tags on video, thumbnail on audio, etc.).
- **Report timing columns:** The **Δ%** column and timing histogram count **thumbnail_small / thumbnail_large** only (median go write ms vs median ffmpeg, 50% gate). The summary **average latency** chart averages **every** check that records ffmpeg/ffprobe ms (duration, probe, thumbs, etc.) except the section checks `subtitle_extract`, `subtitle_window` and `keyframes`, which are timed in their own Subtitles and Keyframes tabs. Those three are also left out of the headline previous-run timing regression count. **duration** and **probe** are single-shot diagnostics, not gated. Duration’s ffmpeg ms uses minimal `format=duration` ffprobe; probe uses full ffprobe JSON (matches `media.Probe` on MP4). Go **duration/probe** ms are measured on an `os.File` reader (not the in-memory preload used for thumbnails).

### Thumbnail compare: ffmpeg ↔ go-media alignment

| Setting | go-media | ffmpeg (harness `ffmpegThumbnailPreset`) |
|--------|----------|----------------------------------------|
| Small size | 256×256 max (`ThumbnailPresetSmall`) | `scale=w='min(256,iw)':h='min(256,ih)':force_original_aspect_ratio=decrease` |
| Large size | 1280×720 max | same with 1280 / 720 |
| Downscale | `ThumbnailFilterArea` → area tile average | `flags=area` on first scale pass |
| Dimensions | `fitThumbSize`: scaled outputs round to the nearest pixel (no forced even size); a source that already fits is made even | `force_original_aspect_ratio=decrease` alone (rounds to nearest, no forced even size), so both sides produce the same dimensions |
| Small quality | JPEG quality **76** | `-q:v` **9** (`31 - (76×29)/100`) |
| Large quality | JPEG quality **90** | `-q:v` **5** |
| H.264 seek | `SeekPercent` **10** (sync sample nearest 10% of **video track**, skipping a tiny black/flat keyframe) | `-ss` = `H264KeyframeTimeSec(10)`; `-skip_frame nokey` + `-skip_loop_filter all` |
| Other video seek | `SeekPercent` = `10%` of **format** duration | `-ss` = `format.duration × 10%` |
| HEIC / HEIF stills | Synth embedded-JPEG fixtures plus `heic_phone_primary` from pinned `test/data/reference_soundboard.heic` | Synth fixtures use display-aligned sidecar JPEGs for ffmpeg; phone HEIC uses pinned `test/data/reference_soundboard_display.png` (ffmpeg decode of the HEIC, not go-media). Sidecar-backed stills skip the thumbnail **timing** gate (ffmpeg input differs from go-media). Regenerate display PNG: `ffmpeg -y -i test/data/reference_soundboard.heic -frames:v 1 test/data/reference_soundboard_display.png`. |
| AV1 video / AVIF still | `mp4_av1`, `mkv_av1`, `webm_av1`, `avif_coded` | Encoded from the seed clip with ffmpeg (SVT-AV1, or libaom if SVT is absent) into `.assets/` when missing. |
| AVIF still (`avif_coded`) | One JPEG frame from the same seed clip as video fixtures (`seedFrameJPEG` @ 2s, 320×180) | Encoded AV1-in-AVIF with the same encoder as `mp4_av1`; not the orange FLAC cover art. |
| H.264 decode | intra keyframe (IDR or open-GOP intra/recovery point), deblock off (`fast=true`) | matches skip flags above |
| Threads | n/a | `-threads 1` (timing fairness) |
| MJPEG / VP8 | container paths in `internal/thumb` | ffmpeg full decode + same scale/q |

**Not bit-identical:** go `image/jpeg` **Quality** uses Go’s quant tables; ffmpeg MJPEG **-q:v** uses libavcodec qscale. The harness maps 1–100 → 2–31 with `ffmpegQScale`; PSNR/SSIM gate visual parity, not identical coefficients. **Colors:** H.264 thumbnails decode to YCbCr; aggressive downscales (e.g. small preset) use **`scaleYCbCrArea` with per-tile RGB averaging** (same definition as full-frame `rgbaFromYCbCr` + area, without a 1080p RGBA buffer). Mild downscales (e.g. 1080p→large) use **YCbCr plane** area (`scaleYCbCrArea` matrix path). `Fast` on the small preset affects MJPEG/cover decode, not the H.264 matrix path. Repeated thumbs from one file can use `isobmff.OpenH264MP4Thumb` to cache `mp4.Probe` + avcC.

MP4 files with a non-zero display rotation (`tkhd` matrix, for example portrait phone video) are fitted to the display box (max width and height swapped for 90/270) and the scaled thumbnail is turned upright, matching ffmpeg's autorotate. Because of the rounding difference above, a scaled thumbnail can be 1 px taller or wider than the ffmpeg preset output.

`TestThumbnailPresetMatchesMedia` and `TestFFmpegQScaleForPresets` in `cmd/gomedia-compare/` guard preset parity.

The compare binary lives in `cmd/gomedia-compare/` so `ffmpeg_test.go` in this directory can remain a lightweight `go test` smoke check against committed `testdata/`. Set `COMPARE_GATE_TEST=1` to run the full gate via `go test` in this package.
