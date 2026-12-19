package safeio

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"io"
	"sync"

	"github.com/klauspost/compress/flate"
	"github.com/klauspost/compress/gzip"
	kpzip "github.com/klauspost/compress/zip"
)

// DefaultMaxPooledBufferBytes caps the capacity of bytes.Buffers returned to
// the internal compression buffer pool so occasional large payloads do not pin
// huge backing arrays in memory indefinitely.
const DefaultMaxPooledBufferBytes = 4 << 20 // 4 MiB

var (
	// ErrDecompressedTooLarge is returned by GunzipBytes when decompressed data
	// exceeds the caller's maxDecompressedBytes limit.
	ErrDecompressedTooLarge = errors.New("safeio: decompressed payload exceeds limit")

	compressBufPool = sync.Pool{
		New: func() any {
			return bytes.NewBuffer(make([]byte, 0, 8192))
		},
	}

	gzipWriterPools  [12]sync.Pool // indexed by level+2 for [-2..9] (flate.HuffmanOnly..flate.BestCompression)
	flateWriterPools [12]sync.Pool
	gzipReaderPool   sync.Pool
)

func compressLevelSlot(level int) int {
	if level < flate.HuffmanOnly || level > flate.BestCompression {
		return flate.DefaultCompression + 2
	}
	return level + 2
}

func normalizeCompressLevel(level int) int {
	if level < flate.HuffmanOnly || level > flate.BestCompression {
		return flate.DefaultCompression
	}
	return level
}

// GetGzipWriter borrows a pooled *gzip.Writer configured for dst and level.
// Callers must call Close on the writer and then invoke the returned release
// function (typically via defer) to return it cleanly to the pool.
func GetGzipWriter(dst io.Writer, level int) (*gzip.Writer, func()) {
	lvl := normalizeCompressLevel(level)
	slot := compressLevelSlot(lvl)
	var gw *gzip.Writer
	if v := gzipWriterPools[slot].Get(); v != nil {
		gw = v.(*gzip.Writer)
		gw.Reset(dst)
	} else {
		var err error
		gw, err = gzip.NewWriterLevel(dst, lvl)
		if err != nil {
			gw = gzip.NewWriter(dst)
		}
	}
	var once sync.Once
	release := func() {
		once.Do(func() {
			gw.Reset(io.Discard)
			gzipWriterPools[slot].Put(gw)
		})
	}
	return gw, release
}

// GetFlateWriter borrows a pooled *flate.Writer configured for dst and level.
// Callers must call Close on the writer and then invoke the returned release
// function to return it cleanly to the pool.
func GetFlateWriter(dst io.Writer, level int) (*flate.Writer, func()) {
	lvl := normalizeCompressLevel(level)
	slot := compressLevelSlot(lvl)
	var fw *flate.Writer
	if v := flateWriterPools[slot].Get(); v != nil {
		fw = v.(*flate.Writer)
		fw.Reset(dst)
	} else {
		var err error
		fw, err = flate.NewWriter(dst, lvl)
		if err != nil {
			fw, _ = flate.NewWriter(dst, flate.DefaultCompression)
		}
	}
	var once sync.Once
	release := func() {
		once.Do(func() {
			fw.Reset(io.Discard)
			flateWriterPools[slot].Put(fw)
		})
	}
	return fw, release
}

type pooledFlateWriteCloser struct {
	fw      *flate.Writer
	release func()
}

func (p *pooledFlateWriteCloser) Write(b []byte) (int, error) {
	return p.fw.Write(b)
}

func (p *pooledFlateWriteCloser) Close() error {
	err := p.fw.Close()
	p.release()
	return err
}

// RegisterPooledZipDeflate installs a pooled flate.Writer compressor on zw for
// zip.Deflate entries, eliminating per-entry 800 KiB flate dictionary
// allocations in multi-file ZIP exports.
func RegisterPooledZipDeflate(zw *zip.Writer, level int) {
	if zw == nil {
		return
	}
	lvl := normalizeCompressLevel(level)
	zw.RegisterCompressor(zip.Deflate, func(out io.Writer) (io.WriteCloser, error) {
		fw, release := GetFlateWriter(out, lvl)
		return &pooledFlateWriteCloser{fw: fw, release: release}, nil
	})
}

// RegisterPooledKPZipDeflate installs a pooled klauspost flate.Writer compressor
// on a klauspost/compress/zip.Writer for Deflate entries.
func RegisterPooledKPZipDeflate(zw *kpzip.Writer, level int) {
	if zw == nil {
		return
	}
	lvl := normalizeCompressLevel(level)
	zw.RegisterCompressor(kpzip.Deflate, func(out io.Writer) (io.WriteCloser, error) {
		fw, release := GetFlateWriter(out, lvl)
		return &pooledFlateWriteCloser{fw: fw, release: release}, nil
	})
}

func getPooledBuf() *bytes.Buffer {
	buf := compressBufPool.Get().(*bytes.Buffer)
	buf.Reset()
	return buf
}

func putPooledBuf(buf *bytes.Buffer) {
	if buf == nil || buf.Cap() > DefaultMaxPooledBufferBytes {
		return
	}
	buf.Reset()
	compressBufPool.Put(buf)
}

// GzipBytes compresses src at level using pooled gzip.Writer and bounded
// scratch buffers, returning an owned compressed byte slice.
func GzipBytes(src []byte, level int) ([]byte, error) {
	buf := getPooledBuf()
	defer putPooledBuf(buf)

	gw, release := GetGzipWriter(buf, level)
	defer release()

	if _, err := gw.Write(src); err != nil {
		return nil, fmt.Errorf("safeio: gzip write: %w", err)
	}
	if err := gw.Close(); err != nil {
		return nil, fmt.Errorf("safeio: gzip close: %w", err)
	}
	out := make([]byte, buf.Len())
	copy(out, buf.Bytes())
	return out, nil
}

// GunzipBytes decompresses src while enforcing maxDecompressedBytes (if > 0)
// to defend against zip-bomb payloads.
func GunzipBytes(src []byte, maxDecompressedBytes int64) ([]byte, error) {
	sr := bytes.NewReader(src)
	var gr *gzip.Reader
	var err error
	if v := gzipReaderPool.Get(); v != nil {
		gr = v.(*gzip.Reader)
		err = gr.Reset(sr)
	} else {
		gr, err = gzip.NewReader(sr)
	}
	if err != nil {
		return nil, fmt.Errorf("safeio: gunzip open: %w", err)
	}
	defer func() {
		_ = gr.Close()
		gzipReaderPool.Put(gr)
	}()

	buf := getPooledBuf()
	defer putPooledBuf(buf)

	var r io.Reader = gr
	if maxDecompressedBytes > 0 {
		r = io.LimitReader(gr, maxDecompressedBytes+1)
	}
	if _, err := buf.ReadFrom(r); err != nil {
		return nil, fmt.Errorf("safeio: gunzip read: %w", err)
	}
	if maxDecompressedBytes > 0 && int64(buf.Len()) > maxDecompressedBytes {
		return nil, ErrDecompressedTooLarge
	}
	out := make([]byte, buf.Len())
	copy(out, buf.Bytes())
	return out, nil
}
