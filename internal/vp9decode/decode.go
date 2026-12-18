package vp9decode

import (
	"errors"

	"github.com/gen2brain/vpx/vp9"
	"github.com/gtsteffaniak/go-media/internal/errs"
)

// MaxDimension bounds each coded dimension before allocating frame buffers.
const MaxDimension = 8192

// Picture owns the visible planes until the caller calls Release.
type Picture = vp9.Picture

// FrameDecoder retains reference frames for a single seek window.
type FrameDecoder struct{ dec vp9.Decoder }

// NewFrameDecoder constructs a bounded decoder.
func NewFrameDecoder() *FrameDecoder {
	return &FrameDecoder{dec: vp9.Decoder{FrameSizeLimit: MaxDimension * MaxDimension}}
}

// Close releases references. Pictures already received remain caller-owned.
func (f *FrameDecoder) Close() { f.dec.Flush() }

// DecodeFramePicture returns the shown picture or nil for an invisible frame.
func (f *FrameDecoder) DecodeFramePicture(packet []byte) (*Picture, error) {
	if err := checkPacket(packet); err != nil {
		return nil, err
	}
	if err := f.dec.Send(packet); err != nil {
		switch {
		case errors.Is(err, vp9.ErrInvalid):
			return nil, errs.Corrupt
		case errors.Is(err, vp9.ErrUnsupported):
			return nil, errs.UnsupProfile("vp9", "unsupported feature")
		}
		return nil, err
	}
	return f.dec.Receive()
}
