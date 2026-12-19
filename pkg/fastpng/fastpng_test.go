package fastpng

import (
	"bytes"
	"image"
	"image/color"
	stdpng "image/png"
	"sync"
	"testing"
)

func makeSyntheticCADRGBA(w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		off := y * img.Stride
		for x := 0; x < w; x++ {
			r := uint8((x*255)/max(1, w) ^ (y & 0x3f))
			g := uint8((y * 255) / max(1, h))
			b := uint8((x + y) & 0xff)
			a := uint8(255)
			if (x+y)%17 == 0 {
				a = uint8(128 + (x & 0x7f))
				r = uint8((uint16(r) * uint16(a)) / 255)
				g = uint8((uint16(g) * uint16(a)) / 255)
				b = uint8((uint16(b) * uint16(a)) / 255)
			}
			img.Pix[off+x*4+0] = r
			img.Pix[off+x*4+1] = g
			img.Pix[off+x*4+2] = b
			img.Pix[off+x*4+3] = a
		}
	}
	return img
}

func makeSyntheticNRGBA(w, h int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetNRGBA(x, y, color.NRGBA{
				R: uint8(x * 7),
				G: uint8(y * 11),
				B: uint8((x ^ y) * 3),
				A: uint8(64 + ((x + y) % 192)),
			})
		}
	}
	return img
}

func makeSyntheticGray(w, h int) *image.Gray {
	img := image.NewGray(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetGray(x, y, color.Gray{Y: uint8((x*3 + y*5) & 0xff)})
		}
	}
	return img
}

func assertImagesPixelExact(t *testing.T, label string, want, got image.Image) {
	t.Helper()
	wb, gb := want.Bounds(), got.Bounds()
	if wb.Dx() != gb.Dx() || wb.Dy() != gb.Dy() {
		t.Fatalf("%s bounds mismatch: got %v, want %v", label, gb, wb)
	}
	for y := 0; y < wb.Dy(); y++ {
		for x := 0; x < wb.Dx(); x++ {
			wr, wg, wbv, wa := want.At(wb.Min.X+x, wb.Min.Y+y).RGBA()
			gr, gg, gbv, ga := got.At(gb.Min.X+x, gb.Min.Y+y).RGBA()
			if wr != gr || wg != gg || wbv != gbv || wa != ga {
				t.Fatalf("%s pixel (%d,%d) mismatch: got (%d,%d,%d,%d), want (%d,%d,%d,%d)",
					label, x, y, gr, gg, gbv, ga, wr, wg, wbv, wa)
			}
		}
	}
}

func TestPixelExactParityWithStdlib(t *testing.T) {
	cases := []struct {
		name string
		img  image.Image
	}{
		{"rgba_1x1", makeSyntheticCADRGBA(1, 1)},
		{"rgba_odd_37x19", makeSyntheticCADRGBA(37, 19)},
		{"rgba_256x256", makeSyntheticCADRGBA(256, 256)},
		{"nrgba_64x48", makeSyntheticNRGBA(64, 48)},
		{"gray_64x48", makeSyntheticGray(64, 48)},
		{"rgba_1080p", makeSyntheticCADRGBA(1920, 1080)},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Reference: stdlib encode -> stdlib decode
			var stdBuf bytes.Buffer
			if err := stdpng.Encode(&stdBuf, tc.img); err != nil {
				t.Fatalf("stdlib Encode: %v", err)
			}
			stdRef, err := stdpng.Decode(bytes.NewReader(stdBuf.Bytes()))
			if err != nil {
				t.Fatalf("stdlib Decode: %v", err)
			}

			// 1. fastpng.Encode -> stdlib Decode
			bDefault, err := EncodeBytes(tc.img)
			if err != nil {
				t.Fatalf("fastpng.EncodeBytes: %v", err)
			}
			gotDefault, err := stdpng.Decode(bytes.NewReader(bDefault))
			if err != nil {
				t.Fatalf("stdlib Decode(fastpng.Encode): %v", err)
			}
			assertImagesPixelExact(t, "fastpng.Encode->stdlib", stdRef, gotDefault)

			// 2. fastpng.EncodeFast -> stdlib Decode
			bFast, err := EncodeFastBytes(tc.img)
			if err != nil {
				t.Fatalf("fastpng.EncodeFastBytes: %v", err)
			}
			gotFast, err := stdpng.Decode(bytes.NewReader(bFast))
			if err != nil {
				t.Fatalf("stdlib Decode(fastpng.EncodeFast): %v", err)
			}
			assertImagesPixelExact(t, "fastpng.EncodeFast->stdlib", stdRef, gotFast)

			// 3. stdlib Encode -> fastpng.Decode + DecodeConfig
			cfg, err := DecodeConfig(bytes.NewReader(stdBuf.Bytes()))
			if err != nil {
				t.Fatalf("fastpng.DecodeConfig: %v", err)
			}
			if cfg.Width != tc.img.Bounds().Dx() || cfg.Height != tc.img.Bounds().Dy() {
				t.Fatalf("DecodeConfig = %dx%d, want %dx%d", cfg.Width, cfg.Height, tc.img.Bounds().Dx(), tc.img.Bounds().Dy())
			}
			gotFromStd, err := Decode(bytes.NewReader(stdBuf.Bytes()))
			if err != nil {
				t.Fatalf("fastpng.Decode: %v", err)
			}
			assertImagesPixelExact(t, "stdlib->fastpng.Decode", stdRef, gotFromStd)
		})
	}
}

func TestConcurrentPoolRace(t *testing.T) {
	img := makeSyntheticCADRGBA(128, 96)
	var wg sync.WaitGroup
	for g := 0; g < 6; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			var buf bytes.Buffer
			for i := 0; i < 8; i++ {
				buf.Reset()
				var err error
				if (id+i)%2 == 0 {
					err = Encode(&buf, img)
				} else {
					err = EncodeFast(&buf, img)
				}
				if err != nil {
					t.Errorf("Encode: %v", err)
					return
				}
				if _, err := DecodeConfig(bytes.NewReader(buf.Bytes())); err != nil {
					t.Errorf("DecodeConfig: %v", err)
					return
				}
			}
		}(g)
	}
	wg.Wait()
}

func BenchmarkEncodeStdlib_1080p(b *testing.B) {
	img := makeSyntheticCADRGBA(1920, 1080)
	var buf bytes.Buffer
	buf.Grow(4 << 20)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		buf.Reset()
		if err := stdpng.Encode(&buf, img); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkEncodeFastPNG_1080p(b *testing.B) {
	img := makeSyntheticCADRGBA(1920, 1080)
	var buf bytes.Buffer
	buf.Grow(4 << 20)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		buf.Reset()
		if err := Encode(&buf, img); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkEncodeFastPNG_BestSpeed_1080p(b *testing.B) {
	img := makeSyntheticCADRGBA(1920, 1080)
	var buf bytes.Buffer
	buf.Grow(4 << 20)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		buf.Reset()
		if err := EncodeFast(&buf, img); err != nil {
			b.Fatal(err)
		}
	}
}
