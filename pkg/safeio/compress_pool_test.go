package safeio

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"compress/gzip"
	"errors"
	"io"
	"sync"
	"testing"

	kpzip "github.com/klauspost/compress/zip"
)

func TestGzipBytesRoundTripAndLimit(t *testing.T) {
	payload := bytes.Repeat([]byte("Nullpunkt-CAD-Telemetry-Block-0123456789\n"), 256)
	for _, lvl := range []int{gzip.NoCompression, gzip.BestSpeed, gzip.DefaultCompression, gzip.BestCompression} {
		gz, err := GzipBytes(payload, lvl)
		if err != nil {
			t.Fatalf("GzipBytes(level=%d): %v", lvl, err)
		}
		got, err := GunzipBytes(gz, int64(len(payload)+16))
		if err != nil {
			t.Fatalf("GunzipBytes(level=%d): %v", lvl, err)
		}
		if !bytes.Equal(got, payload) {
			t.Fatalf("round-trip mismatch at level %d", lvl)
		}
	}

	gz, err := GzipBytes(payload, gzip.DefaultCompression)
	if err != nil {
		t.Fatalf("GzipBytes: %v", err)
	}
	if _, err := GunzipBytes(gz, 64); !errors.Is(err, ErrDecompressedTooLarge) {
		t.Fatalf("expected ErrDecompressedTooLarge, got %v", err)
	}
}

func TestRegisterPooledZipDeflateRoundTripAndRace(t *testing.T) {
	payload := bytes.Repeat([]byte("<svg><path d='M0 0 L100 100'/></svg>\n"), 128)

	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 8 {
				var archive bytes.Buffer
				zw := zip.NewWriter(&archive)
				RegisterPooledZipDeflate(zw, flate.DefaultCompression)
				for _, name := range []string{"sheet_1.svg", "sheet_2.svg", "manifest.json"} {
					w, err := zw.Create(name)
					if err != nil {
						t.Errorf("zip Create(%s): %v", name, err)
						return
					}
					if _, err := w.Write(payload); err != nil {
						t.Errorf("zip Write(%s): %v", name, err)
						return
					}
				}
				if err := zw.Close(); err != nil {
					t.Errorf("zip Close: %v", err)
					return
				}
				zr, err := zip.NewReader(bytes.NewReader(archive.Bytes()), int64(archive.Len()))
				if err != nil {
					t.Errorf("zip NewReader: %v", err)
					return
				}
				if len(zr.File) != 3 {
					t.Errorf("zip entries = %d, want 3", len(zr.File))
					return
				}
				rc, err := zr.File[0].Open()
				if err != nil {
					t.Errorf("zip entry Open: %v", err)
					return
				}
				got, err := io.ReadAll(rc)
				_ = rc.Close()
				if err != nil || !bytes.Equal(got, payload) {
					t.Errorf("zip entry mismatch: err=%v len=%d", err, len(got))
					return
				}
			}
		}()
	}
	wg.Wait()
}

func BenchmarkPooledGzipBytes(b *testing.B) {
	payload := bytes.Repeat([]byte("Nullpunkt-Blueprint-Vector-Payload-1234567890\n"), 256)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if _, err := GzipBytes(payload, gzip.DefaultCompression); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkUnpooledGzipBytes(b *testing.B) {
	payload := bytes.Repeat([]byte("Nullpunkt-Blueprint-Vector-Payload-1234567890\n"), 256)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		var buf bytes.Buffer
		gw, _ := gzip.NewWriterLevel(&buf, gzip.DefaultCompression)
		_, _ = gw.Write(payload)
		_ = gw.Close()
	}
}

func BenchmarkPooledZipDeflate(b *testing.B) {
	payload := bytes.Repeat([]byte("<svg><path d='M0 0 L100 100'/></svg>\n"), 256)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		var archive bytes.Buffer
		zw := zip.NewWriter(&archive)
		RegisterPooledZipDeflate(zw, flate.DefaultCompression)
		for range 4 {
			w, err := zw.Create("sheet.svg")
			if err != nil {
				b.Fatal(err)
			}
			if _, err := w.Write(payload); err != nil {
				b.Fatal(err)
			}
		}
		if err := zw.Close(); err != nil {
			b.Fatal(err)
		}
	}
}

func TestKlauspostStdlibWireInterop(t *testing.T) {
	payload := bytes.Repeat([]byte("Nullpunkt-Wire-Interop-Test-0123456789\n"), 200)

	// 1. Write with klauspost (GzipBytes) -> read with stdlib compress/gzip
	kpGZ, err := GzipBytes(payload, gzip.DefaultCompression)
	if err != nil {
		t.Fatalf("GzipBytes: %v", err)
	}
	stdGR, err := gzip.NewReader(bytes.NewReader(kpGZ))
	if err != nil {
		t.Fatalf("stdlib gzip.NewReader: %v", err)
	}
	gotStd, err := io.ReadAll(stdGR)
	_ = stdGR.Close()
	if err != nil || !bytes.Equal(gotStd, payload) {
		t.Fatalf("klauspost->stdlib gzip mismatch: err=%v len=%d", err, len(gotStd))
	}

	// 2. Write with stdlib compress/gzip -> read with klauspost (GunzipBytes)
	var stdBuf bytes.Buffer
	stdGW := gzip.NewWriter(&stdBuf)
	if _, err := stdGW.Write(payload); err != nil {
		t.Fatalf("stdlib gzip write: %v", err)
	}
	if err := stdGW.Close(); err != nil {
		t.Fatalf("stdlib gzip close: %v", err)
	}
	gotKP, err := GunzipBytes(stdBuf.Bytes(), int64(len(payload)+32))
	if err != nil || !bytes.Equal(gotKP, payload) {
		t.Fatalf("stdlib->klauspost gunzip mismatch: err=%v len=%d", err, len(gotKP))
	}

	// 3. Write with klauspost/compress/zip + RegisterPooledKPZipDeflate -> read with stdlib archive/zip
	var kpArchive bytes.Buffer
	kpZW := kpzip.NewWriter(&kpArchive)
	RegisterPooledKPZipDeflate(kpZW, flate.DefaultCompression)
	w, err := kpZW.Create("model.step")
	if err != nil {
		t.Fatalf("kpzip Create: %v", err)
	}
	if _, err := w.Write(payload); err != nil {
		t.Fatalf("kpzip Write: %v", err)
	}
	if err := kpZW.Close(); err != nil {
		t.Fatalf("kpzip Close: %v", err)
	}
	stdZR, err := zip.NewReader(bytes.NewReader(kpArchive.Bytes()), int64(kpArchive.Len()))
	if err != nil {
		t.Fatalf("stdlib zip.NewReader: %v", err)
	}
	rc, err := stdZR.File[0].Open()
	if err != nil {
		t.Fatalf("stdlib zip Open: %v", err)
	}
	gotZip, err := io.ReadAll(rc)
	_ = rc.Close()
	if err != nil || !bytes.Equal(gotZip, payload) {
		t.Fatalf("kpzip->stdlib zip mismatch: err=%v len=%d", err, len(gotZip))
	}
}

func BenchmarkGunzipBytesKlauspost(b *testing.B) {
	payload := bytes.Repeat([]byte("Nullpunkt-Blueprint-Vector-Payload-1234567890\n"), 256)
	gz, err := GzipBytes(payload, gzip.DefaultCompression)
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if _, err := GunzipBytes(gz, int64(len(payload)+64)); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkGunzipBytesStdlib(b *testing.B) {
	payload := bytes.Repeat([]byte("Nullpunkt-Blueprint-Vector-Payload-1234567890\n"), 256)
	gz, err := GzipBytes(payload, gzip.DefaultCompression)
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		gr, err := gzip.NewReader(bytes.NewReader(gz))
		if err != nil {
			b.Fatal(err)
		}
		_, _ = io.ReadAll(gr)
		_ = gr.Close()
	}
}
