# Supported capabilities

[← Back to README](../README.md) · [Examples](examples.md) · [Live report](https://gtsteffaniak.github.io/go-media/)

What **go-media** implements in pure Go (`CGO_ENABLED=0`). This is **not** a ffmpeg compatibility matrix: it documents library behavior. Where validation or a common fallback exists, the **ffmpeg / ffprobe** equivalent is listed for comparison.

> [!TIP]
> Anything marked ❌ returns a typed error (`ErrUnsupported` or `ErrUnsupportedProfile`), so callers can fall back to [go-ffmpeg](https://github.com/gtsteffaniak/go-ffmpeg) or ffmpeg. See [the fallback example](examples.md#fall-back-to-ffmpeg-when-go-media-says-no).

**Import:** `github.com/gtsteffaniak/go-media/pkg/media`. **Verified against:** ffmpeg 9.1 on every commit ([live report](https://gtsteffaniak.github.io/go-media/), [harness](../test/compare/README.md)).

## Legend

| Symbol | Meaning |
|--------|---------|
| ✅ | Supported |
| 🟡 | Partial or conditional |
| 📋 | Planned |
| 🔬 | Research / not committed |
| ❌ | Out of scope (use ffmpeg) |

---

## Container detection

**API:** `Probe` (format sniff), `Format` constants  

**ffmpeg equivalent:** `ffprobe -show_entries format=format_name`

| Container / extension | Video | Audio | Status | Notes |
|----------------------|:-----:|:-----:|:------:|-------|
| MP4 / `.mp4` | ✅ | ✅ | ✅ | ISO BMFF |
| M4V / `.m4v` | ✅ | — | ✅ | Same family as MP4 |
| M4A / `.m4a` | — | ✅ | ✅ | |
| MOV / `.mov` | ✅ | ✅ | ✅ | |
| 3GP / `.3gp` | ✅ | ✅ | ✅ | |
| MKV / `.mkv` | ✅ | ✅ | ✅ | |
| WebM / `.webm` | ✅ | ✅ | ✅ | |
| WAV / `.wav` | — | ✅ | ✅ | |
| FLAC / `.flac` | — | ✅ | ✅ | |
| OGG Vorbis / `.ogg` | — | ✅ | ✅ | |
| Opus in OGG | — | ✅ | ✅ | |
| MP3 / `.mp3` | — | ✅ | ✅ | |
| M4A AAC (in MP4) | — | ✅ | 🟡 | Container yes; AAC ADTS elementary ❌ |
| AIFF / `.aiff` | — | ✅ | 📋 | |
| AU / `.sun` | — | ✅ | 📋 | |
| MPEG-TS / `.ts`, M2TS / `.m2ts` | ✅ | ✅ | ✅ | PSI probe, duration from PTS; H.264 Annex B and MPEG-2 I-picture thumbnails (PTS seek to the keyframe at or before the target) |
| MPEG-PS / `.mpg` | ✅ | — | 🟡 | Pack-header duration; MPEG-2 I-picture thumbnails |
| AVI / `.avi` | ✅ | 🟡 | ✅ | RIFF `idx1`/OpenDML; MJPEG, MPEG-4 Part 2, H.264 thumbnails |
| FLV | — | — | ❌ | No demux/thumbnail (ffmpeg fallback) |
| WMV / ASF | ✅ | — | ✅ | Probe, duration, WMV3 (Simple/Main) keyframe thumbnails, bit-exact vs ffmpeg; WVC1 Advanced Profile returns `ErrUnsupportedProfile` |
| HEIC / HEIF / AVIF | ✅ | — | ✅ | Embedded JPEG via `iinf`/`iref thmb`/`iloc`; coded HEVC primary image when no JPEG thumb; bytes after the last well-formed top-level box (for example Samsung `sefd` plus a trailer) are ignored, so the coded path still decodes the file; Only the top-level `meta` box is read (≤1 MiB buffered, shared by the irot/imir, JPEG and coded paths); HEIC `irot` and `imir` are composed in `ipma` association order, as HEIF and libheif define it; for the usual irot-then-imir order this is ffmpeg's result (rotate, then mirror) |
| Camera RAW (CR2, CR3, NEF, …) | ✅ | — | ✅ | Embedded JPEG preview extraction |

---

## Duration

**API:** `Duration()` — returns `Duration` + `Source` (`header`, `estimate`, `scan`)

**ffmpeg equivalent:** `ffprobe -show_entries format=duration -of default=noprint_wrappers=1:nokey=1`

| Container / extension | Status | Method / notes |
|----------------------|:------:|----------------|
| MP4, M4V, M4A, MOV, 3GP | ✅ | `mvhd` / movie header; fragmented MP4 (`mvhd` duration 0) uses `mehd`, or the `moof`/`trun` sample durations when `mehd` is absent |
| MKV, WebM | 🟡 | Matroska `Duration` when present; missing on some streamed WebM |
| WAV | ✅ | `data` size ÷ byte rate |
| FLAC | ✅ | `STREAMINFO` total samples ÷ sample rate |
| OGG (Vorbis / Opus) | ✅ | Last page granule position |
| MP3 | 🟡 | Xing / Info / VBRI; else CBR frame-header estimate |
| AIFF, AU | 📋 | |
| MPEG-TS, M2TS, MPEG-PS | 🟡 | Bounded PTS / pack scan |
| AVI | 🟡 | `avih` / stream header |
| AAC (ADTS), FLV | ❌ | |
| WMV, ASF | ✅ | ASF header; matches ffprobe on a 1080p WMV sample |

---

## Stream probe

**API:** `Probe()` — streams, duration, tag flags, subtitle track list

**ffmpeg equivalent:** `ffprobe -show_streams -show_format` (JSON compared field-wise in the compare harness)

### Video containers

| Extension | Status | Typical fields |
|-----------|:------:|----------------|
| `.mp4`, `.m4v`, `.mov`, `.3gp` | ✅ | H.264, MJPEG, … via `stsd` / `tkhd` |
| `.mkv`, `.webm` | ✅ | Codecs via `Tracks`, named with ffprobe codec names |
| `.ts`, `.m2ts`, `.mpg` | 🟡 | PAT/PMT bounded scan |
| `.avi` | 🟡 | `strh`/`strf` video stream |
| FLV | ❌ | |
| WMV, ASF | ✅ | ASF streams; codec names as ffprobe (`vc1`, `wmapro`) |

### Audio containers

| Extension | Status | Typical fields |
|-----------|:------:|----------------|
| `.wav`, `.flac`, `.ogg`, `.mp3`, `.m4a` | ✅ | Sample rate, channels, codec name |
| `.aiff`, `.au` | 🟡 | |
| AAC ADTS | ❌ | |

MP4 sample entries (AV1, ProRes, PCM, AC-3, E-AC-3, Opus, FLAC) and MKV codec IDs map to ffprobe codec names. `Stream.Rotation` reports the `tkhd` display rotation in degrees; `Width` and `Height` stay the coded size, as in ffprobe.

---

## Tags (metadata)

**API:** `ReadTags()`

The internal readers limit an ID3 tag, the Ogg header scan, or the combined selected FLAC and MP4 metadata payloads to 32 MiB. ID3 text and lyrics frames over 1 MiB and compressed or encrypted frames are skipped. Large media payloads outside metadata can be skipped by offset.

**ffmpeg equivalent:** `ffprobe -show_entries format_tags` (and stream tags where applicable); ID3/Vorbis via internal tag readers

| Tag system | Containers / files | Status | Notes |
|------------|-------------------|:------:|-------|
| ID3v1 / ID3v2 | `.mp3` | ✅ | |
| MP4 `ilst` | `.m4a`, `.mp4`, `.m4v`, `.mov` | ✅ | |
| Vorbis comments | `.flac`, `.ogg` | ✅ | |
| Matroska `Tags` | `.mkv`, `.webm` | 📋 | Not implemented; no MKV/WebM tag fixtures in the compare gate yet |
| WAV INFO | `.wav` | 🟡 | Limited (gate fixture has no tags, so it is skipped) |

---

## Embedded artwork

**API:** `HasArtwork()`, `EmbeddedArtwork()`

**ffmpeg equivalent:** `ffmpeg -i file -map 0:v:0 -c copy cover.jpg` or ffprobe disposition `attached_pic`; for audio, extract APIC/`covr`/FLAC picture

| Source | Containers | Status |
|--------|------------|:------:|
| ID3 `APIC` | `.mp3` | ✅ |
| MP4 `covr` | `.m4a`, `.mp4`, `.mov`, … | ✅ |
| FLAC `PICTURE` | `.flac` | ✅ |
| Vorbis cover (METADATA_BLOCK_PICTURE) | `.ogg` | 🟡 |
| MKV attachments | `.mkv`, `.webm` | 📋 |
| HEIC/HEIF/AVIF embedded JPEG (thumbnail API) | `.heic`, `.heif`, `.avif` | ✅ — Not `EmbeddedArtwork()`; use `Thumbnail()`. AVIF without embedded JPEG decodes the AV1 primary item (including grids) |

---

## Lyrics

**API:** `HasLyrics()`, `LyricsFromReader()`, `LyricsSidecar()`, `HasLyricsSidecar()`

**ffmpeg equivalent:** no single standard; often USLT/LYRICS ID3 or custom tags — compare harness uses fixtures + sidecar `.lrc`

| Source | Applies to | Status | Notes |
|--------|------------|:------:|-------|
| Embedded (ID3 USLT, etc.) | Audio containers | 🟡 | Format-dependent. FLAC lyrics match ffprobe in the gate; ffmpeg-written MP3 `USLT` is not surfaced yet |
| Sidecar `.yaml`, `.yml` | Any path with a sibling lyricsfile | ✅ | With a top-level `lines` or `plain` key |
| Sidecar `.ttml`, `.elrc`, `.srt`, `.vtt` | Any path with a sibling file | ✅ | |
| Sidecar `.lrc` | Any path with a sibling file | ✅ | Text matches the file in the gate |

### Sidecar lookup

A sidecar shares the media file path, with the extension replaced (`song.mp3` -> `song.lrc`). Candidates are tried in this order, and the first usable one wins: `.yaml`, `.yml`, `.ttml`, `.elrc`, `.lrc`, `.srt`, `.vtt`.

A candidate is skipped when:

- is not a regular file (symlinks are not followed)
- is larger than 15 MiB
- cannot be read
- is empty or only whitespace
- is YAML that does not parse, or whose first document is not a mapping with a top-level `lines` or `plain` key, so unrelated YAML beside the media is not returned as lyrics

`LyricsSidecar()` returns the file text with surrounding whitespace trimmed, plus the extension without its dot as the format hint. YAML is parsed only for the key check above. Sidecar text is otherwise not validated or converted.

`HasLyricsSidecar()` applies the same rules but returns only whether one was found. YAML is read and parsed in full to verify it's a valid lyricsfile and no unrelated content, to allow fallback to another format. Other formats stop at the first non-space character

Both functions accept optional `allow func(path string) bool` filters, for example to enforce access rules. A candidate that any filter rejects is skipped without being read, and the search moves to the next one. `HasLyrics()` takes no filter, so callers that need one should use `HasLyricsSidecar()` for the sidecar check.

---

## Subtitles

**API:** `ListSubtitleTracks()`, `ExtractEmbeddedSubtitle()` → WebVTT, `ExtractEmbeddedSubtitleWindow()` → WebVTT for a time window, `SubtitleToWebVTT()`, `ExternalSubtitleTracks()`

**ffmpeg equivalent:** `ffprobe -show_streams` (subtitle streams); extract/convert e.g. `ffmpeg -i file -map 0:s:0 out.vtt`

**Windows:** `ExtractEmbeddedSubtitleWindow(r, size, stream, start, duration)` returns the cues that start in `[start, start+duration)` seconds, times relative to `start`, ends not clipped, `WEBVTT\n` when the window has none. It is the in-process counterpart of go-ffmpeg's `ExtractSubtitleWindow` (ffmpeg reading a concat `inpoint`/`outpoint` window with `-copyts -ss 0 -avoid_negative_ts disabled`), and live tests compare the two. Matroska/WebM reads from the first Cluster (Cues are not used, and no Cluster before the window is skipped: a block's relative timecode is bounded by the signed 16-bit range, but a laced block's later laces start at the block time plus a share of its BlockDuration, which is unbounded, so a lace inside the window can sit in a Cluster stored arbitrarily earlier) and stops at the first Cluster whose Timecode is more than 32768 ticks past the window end. 32768 ticks is the full range of a block's signed 16-bit relative timecode, so a cue stored in a much later Cluster is still read. Before the window only Cluster and block headers plus subtitle payloads are read, never other tracks' media, so the read grows with the window's position (the Clusters before it) but not with the rest of the file; MP4 tx3g/wvtt filter the `stts` sample table and read only the samples in range, but building the sample table still processes every sample. Bounds are rounded to microseconds and cue times compared unrounded, as ffmpeg does. Known differences: ffmpeg's WebVTT encoder keeps its tag stack across cues, and a window starts it fresh, as ffmpeg does for a window; MP4 edit lists are not applied (as for whole-track extraction); stpp (TTML) tracks and bitmap codecs return `ErrUnsupported`. On a laced Matroska subtitle block whose later lace falls in the window while ffmpeg's seek lands past the block's Cluster, ffmpeg's window (and so go-ffmpeg's) can miss that lace; go-media returns it.

WebVTT output is a port of ffmpeg's own pipeline (demuxer → text decoder → ASS → `webvtt` encoder/muxer), so it matches `ffmpeg -i file -map 0:s:0 -f webvtt out.vtt` byte for byte: `MM:SS.mmm` timestamps (`HH:` only past an hour), ffmpeg's markup subset (`<b>`, `<i>`, `<u>`, matched by name prefix as ffmpeg 9.0 does), its escaping, and its timing rules. Every kind below is covered by golden tests whose expected output is ffmpeg 9.1's own — the static build CI installs with [`scripts/install-ffmpeg.sh`](../scripts/install-ffmpeg.sh) — (`*.ffmpeg.vtt` next to each fixture, regenerated by [`testdata/gen-subtitles.sh`](../testdata/gen-subtitles.sh), which records the exact version line in [`testdata/subtitle-ffmpeg-version.txt`](../testdata/subtitle-ffmpeg-version.txt)). When the `ffmpeg` on `PATH` prints that same `-version` line the tests also compare against it live; if ffmpeg or ffprobe is missing, does not run, or ffmpeg is another version, the live tests fail.

### Embedded (in video container)

| Codec | Container | Status |
|-------|-----------|:------:|
| `S_TEXT/UTF8`, `S_TEXT/ASCII` (SRT) | `.mkv`, `.webm` | ✅ matches ffmpeg |
| `S_TEXT/ASS`, `S_TEXT/SSA`, `S_ASS`, `S_SSA` | `.mkv` | ✅ matches ffmpeg |
| `D_WEBVTT/*` | `.mkv`, `.webm` | ✅ matches ffmpeg |
| `S_TEXT/WEBVTT` (mkvmerge) | `.mkv` | ✅ go-media only (ffmpeg 7.1 cannot read it) |
| zlib / header-stripping `ContentEncoding`, lacing, `DefaultDuration`, `TimecodeScale` | `.mkv` | ✅ matches ffmpeg |
| `tx3g` (mov_text) | `.mp4`, `.mov` | ✅ matches ffmpeg (styles, stts timing, leading empty edits) |
| `wvtt` | `.mp4` | ✅ go-media only (ffmpeg 7.1 exposes it as a data stream) |
| PGS, VobSub, DVB, HDMV TEXTST, ARIB | `.mkv` | ❌ `ErrUnsupported` naming the format (bitmap/undecodable) |

Intentional differences from ffmpeg:

- A malformed `D_WEBVTT` block drops only that cue; ffmpeg fails the whole cluster and loses every cue until the next one.
- A lace that is not NUL-terminated is read on its own; ffmpeg reads packets as C strings and runs on into the next lace.
- MP4 edit lists with a non-zero `media_time` are ignored; ffmpeg re-bases the track on its first kept sample. (A leading empty edit gives the same result in both, because the ffmpeg CLI subtracts the start time it creates.)
- `tx3g` font colours are not emitted (ffmpeg's ASS colour tags have no WebVTT form and its webvtt encoder drops them too).
- SRT or ASS input with no cues returns an error rather than a bare `WEBVTT` header.
- A cue whose end is before its start (SRT, WebVTT, TTML; ASS/SSA sidecars drop such events like ffmpeg 9.0, and embedded tracks store unsigned durations) ends at the next later cue's start, or is zero-length when there is none. ffmpeg keeps the duration in an unsigned 32-bit millisecond field, so it wraps to about 1193 hours and the text stays on screen for the rest of playback; go-media never shows a cue longer than until the next one.

Matched ffmpeg behaviour worth knowing: an MKV block with no `BlockDuration` and no `DefaultDuration` becomes a zero-length cue; sidecar `.vtt` cue identifiers, settings and `STYLE`/`NOTE` blocks are dropped; ASS/SSA sidecar events with a zero or negative duration are dropped.

ffmpeg version notes: go-media follows ffmpeg 9.1. ffmpeg 7.1 differs in two places the goldens cover: its WebVTT decoder only kept exact `<b>`/`<i>`/`<u>` tags (9.0 also keeps `<i.loud>` and, because it compares name prefixes, any tag starting with `b`, `i` or `u`, such as `<bogus>`) and it emitted zero- and negative-duration ASS events (9.0 moves them to the header). 9.0 also turns inline WebVTT timestamps into `{\kf}` karaoke timing. Through 9.0.2 the WebVTT encoder dropped that timing, so the text output was unchanged; from 9.1 (ffmpeg commit `avcodec/webvttenc: convert ASS karaoke tags into WebVTT cue timestamps`) the encoder turns `\k`, `\K`, `\kf` and `\ko` karaoke segments back into inline `<MM:SS.mmm>` timestamps (`<HH:MM:SS.mmm>` past an hour) at each segment boundary that falls strictly inside the cue and after the previous timestamp, and go-media does the same.

### Sidecar (not a container)

| File types | API | Status |
|------------|-----|:------:|
| `.srt` (UTF-8, UTF-16, BOM, CRLF) | `SubtitleToWebVTT()` | ✅ matches ffmpeg |
| `.vtt` | `SubtitleToWebVTT()` | ✅ matches ffmpeg |
| `.ass`, `.ssa` | `SubtitleToWebVTT()` | ✅ matches ffmpeg |
| Sibling discovery | `ExternalSubtitleTracks()` | ✅ Language is taken from a 2- or 3-letter suffix such as `movie.en.srt` |

---

## Video thumbnails

**API:** `Thumbnail()`, `ThumbnailSmall`, `ThumbnailLarge`, `ThumbnailRasterPNG`, `OptionsForPreset`, `ApplyPreset`

**ffmpeg equivalent (compare harness):** `ffmpeg -ss <seek> -i file -frames:v 1 -vf scale=… -q:v … out.jpg` (H.264: keyframe seek + skip loop filter; see [`test/compare/README.md`](../test/compare/README.md))

Seek default ~**10%** into timeline; sync sample (`stss`) or MKV `Cues`. H.264 sync samples may be IDR or open-GOP keyframes: non-IDR ones decode when all slices are intra or a recovery point SEI has `recovery_frame_cnt` 0, otherwise `ErrUnsupportedProfile`. Returns `ErrUnsupported` / `ErrUnsupportedProfile` when decode or policy rejects the stream, MP4 display rotation (`tkhd`) is applied to the output, as ffmpeg's autorotate does. Scaled outputs round to the nearest pixel, so their size can differ from the ffmpeg preset by 1 px.

**Keyframe snapping (default) vs exact seek:** by default every video thumbnail is the keyframe at or before the seek time, so only one frame is decoded. The image can therefore come from up to one keyframe interval (GOP) before the requested time: about 1–2 s for phone and most web encodes, up to ~10 s for encoder defaults like x264's 250 frames, and occasionally the first frame for files with a single keyframe. Set `ThumbnailOptions.Exact = true` to decode forward from that keyframe to the frame at the seek time; cost grows with the distance from the keyframe. Only VP8 and VP9 honor `Exact` today; H.264, MPEG-2, MPEG-4 Part 2 and WMV3 always use the keyframe (MJPEG frames are all keyframes). The compare harness checks the default keyframe mode against ffmpeg seeked to the same keyframe.

**Colour (matches ffmpeg):** H.264 honors the SPS VUI range and matrix (MP4 `colr` is not read); untagged video is BT.601 limited at all resolutions; JPEG/WebP output is BT.601 for every source (ffmpeg's YUV→YUV capture drops the matrix tag), PNG keeps the tag; VP8 is BT.601 limited. Residuals: ~5 dB PSNR lower on full-range/BT.709 sources (RGB clipping) and JPEG quantizer differences.

### By video codec

| Codec | Containers | Status | Notes |
|-------|------------|:------:|-------|
| **MJPEG** | MP4, MOV, MKV, … | ✅ | Direct frame extract |
| **VP8** | `.webm`, `.mkv` | ✅ | Pure-Go VP8 decode (`gen2brain/vpx`); keyframe by default, `Exact` decodes forward to the seek frame |
| **MPEG-2** I-picture | MP4/MOV (`mp4v`), MPEG-PS, MPEG-TS | ✅ | Pure-Go intra decode |
| **WMV3** (VC-1 Simple / Main) | ASF, WMV | ✅ | Intra keyframe decode, bit-exact vs ffmpeg |
| **WVC1** (VC-1 Advanced) | ASF, WMV | ❌ | `ErrUnsupportedProfile` |
| **H.264** Baseline CAVLC, 8-bit 4:2:0 intra keyframe (IDR or open-GOP) | MP4, MOV, M4V, MKV (`V_MPEG4/ISO/AVC`), … | ✅ | Clean-room intra decoder; MKV keyframes come from `Cues` with SPS/PPS from `CodecPrivate` (avcC), bit-exact vs ffmpeg |
| **H.264 `avc3`** (in-band SPS/PPS) | MP4, MOV | ✅ | SPS/PPS read from the keyframe sample; an SPS in the sample wins over avcC, as in ffmpeg. avcC may be absent or empty |
| **H.264** Main / High CABAC intra | MP4, MOV, M4V, MKV, … | ✅ | |
| **H.264** High 10 (9/10-bit 4:2:0) intra | MP4, MOV, M4V, MKV, … | ✅ | CAVLC and CABAC, 4x4/8x8 transforms; reconstruction bit-exact with ffmpeg's 10-bit output, then rounded to 8 bits |
| **H.264** interlaced, >10-bit, 4:2:2, 4:4:4, inter prediction | — | ❌ | `ErrUnsupportedProfile`; planned. Inter prediction is also why H.264 does not honor `Exact` |
| **MPEG-4 Part 2** SP/ASP I-VOP (DivX, XviD, lavc `mpeg4`) | MP4, MOV (`mp4v`), MKV (`V_MPEG4/ISO/ASP`) | ✅ | H.263 and MPEG quantisation, custom matrices, alternate scan, field DCT, resync markers, DivX packed B-frames; bit-exact with ffmpeg (`simple_idct`). See [`MPEG4.md`](MPEG4.md) |
| **MPEG-4 Part 2** shape, sprites/GMC, data partitioning, RVLC, NEWPRED, reduced resolution, scalability, Studio, short header (H.263) | — | ❌ | `ErrUnsupportedProfile` naming the tool |
| **VP9** profile 0, 8-bit 4:2:0 | `.webm`, `.mkv` | ✅ | Keyframe by default, `Exact` decodes forward to the seek frame. Pure-Go VP9 decode via `gen2brain/vpx/vp9`. Frames wider or taller than 8192 are rejected before any buffer is allocated (`ErrUnsupportedProfile`). |
| **HEVC** Main / Main 10 / Main Still Picture, 4:2:0 (8–10-bit) intra IRAP/IDR | MP4/MOV (`hvc1`/`hev1`), MKV (`V_MPEGH/ISO/HEVC`), HEIC/HEIF primary image | ✅ | `gen2brain/h265` via `internal/hevcdecode`; keyframe snap by default; Main 10 decoded to 8-bit thumbs; 4:2:2/4:4:4/monochrome per h265 decoder Video frames above 8192×4352 luma samples (MaxLumaPs of level 6.x) return `ErrUnsupportedProfile`. |
| **AV1** 8/10/12-bit 4:2:0 intra keyframe | MP4/MOV (`av01`), MKV/WebM (`V_AV1`), AVIF primary still/grid | ✅ | MP4/MKV/WebM and AVIF via [gen2brain/gav1d](https://github.com/gen2brain/gav1d) (`internal/av1decode`); high bit depth rounded to 8-bit; 4:2:2/4:4:4 chroma averaged to 4:2:0. **Video (MP4/MKV/WebM):** keyframe at or before seek (same as HEVC); film grain skipped; `Exact` not honored (keyframe-only decoder); sequence-header `matrix_coefficients` and `color_range` honored like the HEVC path (0/2 and untagged → BT.601 limited, ffmpeg's swscale default); frames above the configured cap (`ThumbnailOptions.MaxAV1FrameLongSide` / `MaxAV1FrameShortSide`, default DCI 4K 4096×2160 either orientation) return `ErrUnsupportedProfile` so callers fall back to ffmpeg, with the area checked against the frame header before any picture memory is allocated; nothing is held between thumbnails. **AVIF:** decodes the primary still or grid (no seek or `Exact`); film grain applied; `clap`/`irot`/`imir` applied like ffmpeg's autorotate; nclx matrix and range honored like the HEVC path; high-bit-depth or transformed (RGB) output is converted straight to 4:2:0 with 2×2 chroma averaging (measured closer to ffmpeg than top-left sampling); decoded area honors `ThumbnailOptions.MaxSourcePixels` clamped to 2^27 pixels. gav1d tiles a frame over up to GOMAXPROCS goroutines per decode; its AVIF API has no thread option and a global cap measured as no win, so none is applied |

### Cover art instead of video frame

**Option:** `ThumbnailOptions.PreferEmbedded`

| Container | Status |
|-----------|:------:|
| MP4, M4A, MOV, MP3, FLAC | ✅ |
| MKV, WebM | 📋 |

---

## Thumbnail output encoding

**API:** `ThumbnailOptions.Format`, `Quality` / `JPEGQuality`

**ffmpeg equivalent:** `-f image2`, `-q:v` (JPEG), PNG/WebP encoders in ffmpeg

| Output | Status | Notes |
|--------|:------:|-------|
| JPEG | ✅ | Primary; stdlib `image/jpeg` |
| PNG | ✅ | stdlib; `ThumbnailRasterPNG` for lossless raster |
| WebP lossless | ✅ | `Format: webp-lossless` |
| WebP lossy | 🔬 | |

---

## H.264 / MP4 helpers (advanced)

**API:** `MP4KeyframeSamples()`, `DecodeH264Keyframe()`, `H264KeyframeYUV420()`, `H264KeyframeTimeSec()`

**ffmpeg equivalent:** `ffprobe` sample index / `ffmpeg -frames:v 1` raw YUV for metrics

| Capability | Containers | Status |
|------------|------------|:------:|
| MP4 sync sample index | `.mp4`, `.mov`, `.m4v`, `.3gp` | ✅ |
| Keyframe (IDR / open-GOP) decode to RGB/YUV (for MKV, `H264KeyframeTimeSec` returns the keyframe block timestamp) | H.264 in MP4/MOV/MKV | ✅ |
| Gated profiles (`ErrUnsupportedProfile`) | — | — | Profiles that fail timing gate in `gatedProfiles` (`internal/h264/sps.go`); none gated today |

---

## Keyframe times (HLS segment planning)

**API:** `KeyframeTimes()`, `KeyframeTimesWithin()`

**ffmpeg equivalent:** `ffprobe -select_streams v:0 -show_entries packet=pts_time,dts_time,flags` filtered to `K` packets

| Capability | Containers | Status | Notes |
|------------|------------|:------:|-------|
| Keyframe pts of the first video stream | `.mp4`, `.mov`, `.m4v` | ✅ | moov tables only: `stss`/`stps`, `stts`, signed `ctts`; one media edit with optional leading empty edits applied like ffmpeg's `mov_fix_index` |
| | `.mkv`, `.webm` | ✅ | Cues when they index the video track (no Cluster reads); otherwise a Cluster walk reading block headers only |
| Fragmented MP4, several media edits, zero-length edits | — | ❌ `ErrUnsupported` | fall back to ffprobe |

Times are container pts (ffprobe's `pts_time`; a non-zero `start_time` is kept), ascending, unique, and non-negative. A live comparison test encodes MP4/MOV/MKV/WebM variants (B-frames, edit-list cuts, empty edits, negative ctts, Cue-less Matroska, shifted start) and diffs against ffprobe. Known differences: ffprobe's parsers can also flag a non-sync H.264/HEVC sample as key when its bitstream is an IDR or carries a recovery point SEI, which go-media does not read; and a Matroska muxer that writes fewer CuePoints than keyframes gives a subset. Both only make segments longer.

---

## HEIF display transform

**API:** `HEIFTransform()` returns the primary item's `irot`/`imir` (`ImageTransform`), reading only the top-level `meta` box. `Thumbnail()` already applies it; this is for callers that decode HEIC some other way. Missing item properties return `ErrUnsupported` rather than "no transform".

---

## Runtime

| API | Purpose |
|-----|---------|
| `SIMDActive()` | Whether experiment `GOEXPERIMENT=simd` kernels are active (not required for production) |

---

## Public API index

| Function | Purpose |
|----------|---------|
| `Probe` | Format, duration, streams, tags flags, subtitle tracks |
| `Duration` | Duration + source |
| `ReadTags` | Title, artist, album, … |
| `InspectAudio` | Tags, embedded lyrics flag, and optional cover bytes from one parse (use this instead of `ReadTags` + `HasLyrics` + `EmbeddedArtwork`) |
| `HasArtwork`, `EmbeddedArtwork` | Cover image bytes |
| `HasLyrics`, `LyricsFromReader`, `LyricsSidecar`, `HasLyricsSidecar` | Lyrics |
| `ListSubtitleTracks`, `ExtractEmbeddedSubtitle`, `ExtractEmbeddedSubtitleWindow`, `SubtitleToWebVTT`, `ExternalSubtitleTracks` | Subtitles |
| `Thumbnail`, `ThumbnailSmall`, `ThumbnailLarge`, `ThumbnailRasterPNG` | Thumbnails |
| `ApplyPreset`, `OptionsForPreset` | FileBrowser-style presets |
| `AllThumbnailFilters`, `ThumbnailFilterLabel` | Scaler metadata |
| `MP4KeyframeSamples` | Sync samples |
| `KeyframeTimes`, `KeyframeTimesWithin` | Keyframe pts of the first video stream (MP4/MOV/MKV/WebM) from the container index. Same as ffprobe when the index flags every keyframe; a subset when ffprobe also flags keyframes from the bitstream (for example with its H.264 and AV1 parsers) or Matroska Cues skip some |
| `HEIFTransform` | HEIC/HEIF/AVIF `irot`/`imir` display transform |
| `DecodeH264Keyframe`, `H264KeyframeYUV420`, `H264KeyframeTimeSec` | H.264 metrics / debug |
| `SIMDActive` | SIMD experiment status |
| `Unsupported`, `UnsupportedProfile` | Error helpers |

**Errors:** `ErrUnsupported`, `ErrUnsupportedProfile`, `ErrCorrupt`, `ErrNotMedia`.

**Unsupported thumbnail reasons.** Every thumbnail fallback says exactly why, prefixed by the container, while still matching `errors.Is(err, ErrUnsupported)` (or `ErrUnsupportedProfile` for codec feature gaps). The reason is built only from state the index already read, so it adds no I/O. Examples:

| Message (after `media: unsupported thumbnail: `) | Meaning |
|---|---|
| `mp4: no moov box` / `mp4: moov exceeds 64 MiB` / `mp4: "moov" box at offset N: size S invalid (...)` | Container index cannot be built (missing, oversized or truncated moov) |
| `mp4: moov has no trak boxes` / `mp4: no video track` | Nothing to decode |
| `mp4: video codec hvc1 (HEVC) not supported` | Video sample entry fourcc and codec name (ffprobe wording) |
| `mp4 seek: fragmented MP4: no moof boxes after moov` / `no sync sample for track N in M moof boxes` / `duration unknown ...` | fragmented file whose fragments cannot be located or contain no keyframe |
| `mp4: avcC box missing from avc1 sample entry` / `mp4: avcC invalid: ...` | H.264 decoder configuration unusable |
| `mp4: sync sample N unreadable (...)` | Keyframe bytes could not be read |
| `mp4: esds box missing from mp4v sample entry` / `mp4: esds has no DecoderConfigDescriptor` | MPEG-4 decoder configuration unusable |
| `matroska: no decodable V_VP8 frame near seek target (...)` | Matroska VP8/MJPEG seek or decode failed |
| `mp3: no embedded cover art` | Audio file without artwork |
| `<format>: container has no thumbnail decoder in go-media` | Other containers |

MPEG-4 Part 2 gaps use `media: unsupported profile mpeg4 keyframe: ...`, for example `binary shape (video_object_layer_shape=1) not supported`, `sprite coding / GMC (sprite_enable=2) not supported`, `reversible VLC with data partitioning ...`, `sync sample starts with a P-VOP, not an I-VOP ...`, `short video header (H.263 baseline in MPEG-4) not supported`.

H.264 profile gaps use `media: unsupported profile h264: ...` (for example `12-bit luma / 12-bit chroma (profile_idc 244); decoder supports 8, 9 and 10 bits`, `chroma format 2 (need 4:2:0)`).

## Fragmented H.264 MP4

Fragmented MP4 (`frag_keyframe+empty_moov`, `default_base_moof`, CMAF, ismv)
H.264 thumbnails are supported. The seek picks the keyframe at or before the
target decode time, like ffmpeg's fast `-ss`. When `mfra`/`tfra` is present
the lookup is a binary search (cost independent of file length); otherwise
top-level box headers are hopped from the end of `moov` and only `moof`
payloads are read. `tfhd`/`trex` defaults, base-data-offset,
default-base-is-moof, `first_sample_flags` and non-sync / depends-on flags are
honored. Black-frame keyframe skipping used for progressive MP4 is not applied
to fragmented files.

## High bit depth H.264 (High 10)

9- and 10-bit 4:2:0 keyframes decode on a separate scalar `uint16` path
(`internal/h264/cleanroom/decode/hbd*.go`); 8-bit streams keep the byte/SIMD
path unchanged. As in ffmpeg: intra DC default `1<<(BitDepth-1)`, QP range
`[-QpBdOffsetY, 51]` with `QP'Y = QPY + QpBdOffsetY` dequantization (no
int16 saturation), chroma `QP'C` with `QpBdOffsetC`, clipping to
`(1<<BitDepth)-1`, I_PCM samples at the stream bit depth (deblocked with
`QP'Y = 0`), and deblocking `alpha/beta/tc0` scaled by `1<<(BitDepth-8)`.
The decoded planes are rounded to 8 bits (`(v + (1<<(bd-9))) >> (bd-8)`)
before the shared RGB/scaler stage. The rounded planes equal ffmpeg's
`-pix_fmt yuv420p10le` output rounded the same way (0 differing samples on
High 10 CAVLC, CABAC and 8x8-transform assets at several seeks, including
negative QP and chroma QP offsets). Caveat: RGB is produced from the 8-bit
planes; ffmpeg's swscale converts 10-bit YUV to RGB directly with different
chroma interpolation, so full-resolution PNGs differ from ffmpeg's direct
10-bit→rgb24 by ~31–35 dB PSNR on noisy test content while matching
ffmpeg's 8-bit YUV→RGB path at the usual ~44 dB. 4:2:2, 4:4:4 and depths
above 10 bits still return `ErrUnsupportedProfile` with the exact depth.

## MPEG-4 Part 2 (DivX / XviD / mp4v)
Simple and Advanced Simple Profile I-VOPs decode in pure Go
(`internal/mpeg4`, see [`MPEG4.md`](MPEG4.md)) from MP4/MOV `mp4v`
(esds objectTypeIndication 0x20) and Matroska `V_MPEG4/ISO/ASP|SP|AP`.
Output is bit-exact with ffmpeg's `mpeg4` decoder using `simple_idct`
(its default for every stream except XviD-built ones, where ffmpeg picks
the XviD IDCT; those match `-idct simple` bit-exactly and the default to
~75 dB PSNR). Unsupported coding tools return `ErrUnsupportedProfile`
naming the tool, for example
`mpeg4 keyframe: data partitioning (data_partitioned=1) not supported`.
AVI uses `internal/avi` (RIFF, `idx1`/OpenDML) for MJPEG, MPEG-4 Part 2, and H.264
thumbnail paths; other VFW fourccs return typed unsupported errors.
