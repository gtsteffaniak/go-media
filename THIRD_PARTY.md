# Third-party code

## H.264 SPS validation (`internal/h264/sps.go`)

Written for go-media against ITU-T H.264 7.3.2.1.1. It replaced `github.com/Eyevinn/mp4ff` (`avc.ParseSPSNALUnit`) and keeps the same accept/reject results. MP4 **container** access uses **`github.com/abema/go-mp4`**.

## Matroska header decode (`internal/matroska/ebml.go`)

Written for go-media. It decodes the Segment Info and Tracks elements and replaced `github.com/at-wat/ebml-go` (`Unmarshal`), with the same rules and results. The element ID and type table (`ebml_table.go`) is the Matroska schema, as listed by ebml-go v0.19.4.

## H.264 intra decode (`internal/h264/cleanroom`)

Decode-only intra path for thumbnails. **No Eyevinn/hi264.** Slice/MB implementation is derived from **[mgvs/go-openh264](https://github.com/mgvs/go-openh264)** (BSD-2-Clause; ITU-T / openh264 design references) vendored under `internal/h264/cleanroom/` — see **`THIRD_PARTY_NOTICES.md`**, `NOTICE-mgvs`, and `LICENSE-mgvs-BSD-2`. Hot IDCT/recon paths call `internal/kernels/h264` (portable Go; optional `GOEXPERIMENT=simd` kernels). SPS policy and MP4 wiring remain in `internal/h264`. Regenerate `default.pgo` after decode changes (`make pgo`).

## MPEG-4 Part 2 intra decode (`internal/mpeg4`)

Written for go-media against ISO/IEC 14496-2, with ffmpeg's `mpeg4` decoder
as the behavioural reference (no ffmpeg source copied). The VLC/scan table data
comes from oxideav-mpeg4video (MIT), see **`THIRD_PARTY_NOTICES.md`**.

## MPEG-2 Video intra decode (`internal/mpeg2video`)

Adapted from **[32bitkid/mpeg](https://github.com/32bitkid/mpeg)** (MIT) into
`internal/mpeg2video` with go-media error types and I-picture-only entry via
`DecodeKeyframe`. Transport (`internal/mpegts`) and program stream
(`internal/mpegps`) demux code comes from the same upstream, integrated for
probe, duration, and thumbnails. ffmpeg 9.1 is the behavioural reference for
tests.

## VP9 keyframe decode (`internal/vp9decode`)

Thumbnail VP9 decode uses **[gtsteffaniak/go-vpx](https://github.com/gtsteffaniak/go-vpx)**, a fork of [thesyncim/govpx](https://github.com/thesyncim/govpx) carrying a VP9 frame-edge entropy-context fix (BSD-3-Clause; libvpx-derived), for profile 0, 8-bit 4:2:0 packets. Non-profile-0 streams return `ErrUnsupportedProfile`.

**Why a direct dependency (not vendored):** A clean-room VP9 decoder would duplicate thousands of lines of bitstream and loop-filter code already maintained as pure Go in govpx. The module is **CGO-free**, has **no WASM**, and is the same class of dependency as abema/go-mp4 for containers — one focused library for one codec. go-media wraps it in `internal/vp9decode` (BT.601 limited-range thumb output, error mapping, superframe handling) so the public API stays stable if the backend ever changes.

## HEVC keyframe decode (`internal/hevcdecode`)

Thumbnail HEVC decode uses **[gen2brain/h265](https://github.com/gen2brain/h265)** (MIT), a pure-Go HEVC/HEIC codec with amd64/arm64/riscv64 assembly tiers (AVX2/AVX-512 on capable x86). go-media wraps it for MP4/MKV sync-sample seek and HEIF primary items when no embedded JPEG thumbnail exists. Inter prediction is decoded when required to reach an IRAP keyframe; thumbnail mode always snaps to the keyframe at or before the seek time on video. See **`docs/DECODER_PATTERNS.md`** and **`THIRD_PARTY_NOTICES.md`** (rust_h265 / oxideav-h265 lineage in upstream h265).

## AV1 keyframe decode (`internal/av1decode`)

Thumbnail AV1 decode uses **[gen2brain/gav1d](https://github.com/gen2brain/gav1d)** (BSD-2-Clause), a pure-Go, bit-exact port of dav1d with amd64/arm64/riscv64 assembly and no dependencies:

- MP4/MKV/WebM keyframes via the `av1` package's `Decoder`, with film grain skipped (`SkipFilmGrain`) and a DCI 4K (4096×2160) frame-size limit (`FrameSizeLimit`) checked before any picture memory is allocated. A fresh decoder per thumbnail is flushed before returning, so nothing is held between calls.
- AVIF stills and grids via `avif.DecodeColor`, with film grain applied.

10/12-bit output is down-converted to 8-bit YCbCr for JPEG/WebP thumbs.

## ID3 genres

The ID3 genre table in `internal/tagread/genres.go` comes from [dhowden/tag](https://github.com/dhowden/tag/blob/3d75831295e8/id3v2.go) at 3d75831295e8. See [the BSD-2-Clause license](internal/tagread/LICENSE) and THIRD_PARTY_NOTICES.md for redistribution terms.
