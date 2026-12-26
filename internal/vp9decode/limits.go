package vp9decode

import "github.com/gtsteffaniak/go-media/internal/errs"

// FrameSizeLimit only bounds area. Inspect every coded size before Send,
// including invisible frames inside a VP9 superframe (spec section 6.4).
func checkPacket(b []byte) error {
	if len(b) == 0 {
		return errs.Corrupt
	}
	marker := b[len(b)-1]
	if marker&0xe0 != 0xc0 {
		return checkHeader(b)
	}
	count, width := int(marker&7)+1, int(marker>>3&3)+1
	index := len(b) - 2 - count*width
	if index < 0 || b[index] != marker {
		return errs.Corrupt
	}
	payload, sizes := b[:index], b[index+1:]
	for range count {
		var n uint64
		for j := range width {
			n |= uint64(sizes[j]) << (8 * j)
		}
		sizes = sizes[width:]
		if n > uint64(len(payload)) {
			return errs.Corrupt
		}
		if n != 0 {
			if err := checkHeader(payload[:n]); err != nil {
				return err
			}
			payload = payload[n:]
		}
	}
	if len(payload) != 0 {
		return errs.Corrupt
	}
	return nil
}

// checkHeader follows the profile-0 uncompressed header through frame_size
// (VP9 sections 6.2.1–6.2.5). Reference sizes have already passed this check.
func checkHeader(b []byte) error {
	if len(b) == 0 || b[0]>>6 != 2 {
		return errs.Corrupt
	}
	if b[0]&0x30 != 0 {
		return errs.UnsupProfile("vp9", "only profile 0 (8-bit 4:2:0) supported")
	}
	if b[0]&8 != 0 {
		return nil
	} // show_existing_frame
	// At most 8 + 1 + 2 + 24 + 8 + 32 bits are needed.
	var header [10]byte
	copy(header[:], b)
	pos := 8
	read := func(n int) int {
		v := 0
		for range n {
			v = v<<1 | int(header[pos/8]>>(7-pos%8)&1)
			pos++
		}
		return v
	}
	if b[0]&4 == 0 {
		pos += 24 + 4 // sync code and profile-0 color config
	} else {
		intra := b[0]&2 == 0 && read(1) != 0
		if b[0]&1 == 0 {
			pos += 2
		} // reset_frame_context
		if intra {
			pos += 24 + 8 // sync code and refresh flags
		} else {
			pos += 8 + 3*4 // refresh flags and reference indices with sign bias
			if read(3) != 0 {
				return nil
			} // frame_size_with_refs
		}
	}
	w, h := read(16)+1, read(16)+1
	if (pos+7)/8 > len(b) {
		return errs.Corrupt
	}
	if w > MaxDimension || h > MaxDimension {
		return errs.UnsupProfile("vp9", "frame size exceeds limit")
	}
	return nil
}
