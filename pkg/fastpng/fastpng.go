// Package fastpng provides a pure-Go (CGO_ENABLED=0) SIMD-accelerated PNG
// encoder/decoder backed by github.com/MoeForge/moego/png (MIT) with pooled
// encoder buffers for zero/low-allocation frame and screenshot encoding.
//
// Output is pixel-exact with encoding/image/png: decoding any fastpng stream
// with stdlib image/png produces identical 16-bit RGBA colors at every pixel.
package fastpng

import (
	"bytes"
	"image"
	"io"
	"sync"

	moepng "github.com/MoeForge/moego/png"
)

type syncBufferPool struct {
	pool sync.Pool
}

func (p *syncBufferPool) Get() *moepng.EncoderBuffer {
	if v := p.pool.Get(); v != nil {
		return v.(*moepng.EncoderBuffer)
	}
	return nil
}

func (p *syncBufferPool) Put(b *moepng.EncoderBuffer) {
	if b != nil {
		p.pool.Put(b)
	}
}

var (
	sharedPool = &syncBufferPool{}

	defaultEnc = moepng.Encoder{
		CompressionLevel: moepng.DefaultCompression,
		BufferPool:       sharedPool,
	}
	fastEnc = moepng.Encoder{
		CompressionLevel: moepng.BestSpeed,
		BufferPool:       sharedPool,
	}
	bestEnc = moepng.Encoder{
		CompressionLevel: moepng.BestCompression,
		BufferPool:       sharedPool,
	}
)

// Encode writes m to w as a PNG using DefaultCompression with pooled buffers.
func Encode(w io.Writer, m image.Image) error {
	return defaultEnc.Encode(w, m)
}

// EncodeFast writes m to w as a PNG using BestSpeed with pooled buffers, ideal
// for high-throughput turntable frames, headless renders, and live previews.
func EncodeFast(w io.Writer, m image.Image) error {
	return fastEnc.Encode(w, m)
}

// EncodeBestCompression writes m to w as a PNG using BestCompression with pooled buffers.
func EncodeBestCompression(w io.Writer, m image.Image) error {
	return bestEnc.Encode(w, m)
}

// EncodeBytes encodes m into a newly allocated PNG byte slice at DefaultCompression.
func EncodeBytes(m image.Image) ([]byte, error) {
	var buf bytes.Buffer
	if err := defaultEnc.Encode(&buf, m); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// EncodeFastBytes encodes m into a newly allocated PNG byte slice at BestSpeed.
func EncodeFastBytes(m image.Image) ([]byte, error) {
	var buf bytes.Buffer
	if err := fastEnc.Encode(&buf, m); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// Decode decodes a PNG image from r.
func Decode(r io.Reader) (image.Image, error) {
	return moepng.Decode(r)
}

// DecodeConfig reads only the PNG header from r and returns its dimensions and color model.
func DecodeConfig(r io.Reader) (image.Config, error) {
	return moepng.DecodeConfig(r)
}
