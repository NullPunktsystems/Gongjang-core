package neural

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"strconv"
	"sync"

	"github.com/klauspost/compress/gzip"
)

const (
	maxResNetDecompressedBytes = 64 << 20  // 64 MiB zip-bomb guard for per-task ResNet checkpoints
	maxAeroDecompressedBytes   = 128 << 20 // 128 MiB zip-bomb guard for unified multi-task Aero checkpoints
	maxPooledDecompBufCap      = 24 << 20  // 24 MiB cap on pooled decompression buffers
)

var (
	neuralGzipReaderPool sync.Pool
	neuralDecompBufPool  = sync.Pool{
		New: func() any {
			return bytes.NewBuffer(make([]byte, 0, 256<<10))
		},
	}

	keyHiddenDim = []byte(`"hidden_dim":`)
	keyNumBlocks = []byte(`"num_blocks":`)
	keyInputProj = []byte(`"input_proj"`)
)

func getNeuralDecompBuf(capHint, maxBytes int) *bytes.Buffer {
	buf := neuralDecompBufPool.Get().(*bytes.Buffer)
	buf.Reset()
	if capHint > buf.Cap() && capHint <= maxBytes {
		buf.Grow(capHint)
	}
	return buf
}

func putNeuralDecompBuf(buf *bytes.Buffer) {
	if buf == nil || buf.Cap() > maxPooledDecompBufCap {
		return
	}
	buf.Reset()
	neuralDecompBufPool.Put(buf)
}

func borrowNeuralGzipReader(r io.Reader) (*gzip.Reader, error) {
	if v := neuralGzipReaderPool.Get(); v != nil {
		gr := v.(*gzip.Reader)
		if err := gr.Reset(r); err != nil {
			neuralGzipReaderPool.Put(gr)
			return nil, err
		}
		return gr, nil
	}
	return gzip.NewReader(r)
}

func releaseNeuralGzipReader(gr *gzip.Reader) {
	if gr == nil {
		return
	}
	_ = gr.Close()
	neuralGzipReaderPool.Put(gr)
}

func gzipCapHint(gzData []byte, maxBytes int) int {
	capHint := len(gzData) * 3
	if len(gzData) >= 4 {
		isize := int(binary.LittleEndian.Uint32(gzData[len(gzData)-4:]))
		if isize > capHint && isize <= maxBytes {
			capHint = isize
		}
	}
	if capHint > maxBytes {
		capHint = maxBytes
	}
	return capHint
}

func parseHeaderInt(head, key []byte) int {
	idx := bytes.Index(head, key)
	if idx < 0 {
		return 0
	}
	s := head[idx+len(key):]
	i := 0
	for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
		i++
	}
	start := i
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	if i == start {
		return 0
	}
	v, err := strconv.Atoi(string(s[start:i]))
	if err != nil {
		return 0
	}
	return v
}

// preallocateResNetSlab inspects the checkpoint header and allocates a single
// contiguous float64 weight slab for all member/block slices (len=0, cap=needed)
// so fastjson.Unmarshal writes directly into the slab with zero growslice churn.
func preallocateResNetSlab(data []byte, ckpt *ResNetCheckpoint) {
	head := data
	if len(head) > 2048 {
		head = head[:2048]
	}
	hDim := parseHeaderInt(head, keyHiddenDim)
	nBlocks := parseHeaderInt(head, keyNumBlocks)
	if hDim <= 0 || hDim > 4096 || nBlocks <= 0 || nBlocks > 32 {
		return
	}
	nMembers := bytes.Count(data, keyInputProj)
	if nMembers <= 0 || nMembers > 32 {
		return
	}
	const maxIO = 32
	perBlock := 2*hDim + (hDim*hDim + hDim) + (hDim*hDim + hDim)
	perMember := (maxIO*hDim + hDim) + nBlocks*perBlock + 2*hDim + (2*maxIO*hDim + 2*maxIO)
	slab := make([]float64, nMembers*perMember)
	off := 0
	take := func(capN int) []float64 {
		s := slab[off : off : off+capN]
		off += capN
		return s
	}

	ckpt.Members = make([]ResNetMember, nMembers)
	for mi := 0; mi < nMembers; mi++ {
		mem := &ckpt.Members[mi]
		mem.InputProj.W = take(maxIO * hDim)
		mem.InputProj.B = take(hDim)
		mem.Blocks = make([]ResNetBlock, nBlocks)
		for bi := 0; bi < nBlocks; bi++ {
			blk := &mem.Blocks[bi]
			blk.LN.Gamma = take(hDim)
			blk.LN.Beta = take(hDim)
			blk.FC1.W = take(hDim * hDim)
			blk.FC1.B = take(hDim)
			blk.FC2.W = take(hDim * hDim)
			blk.FC2.B = take(hDim)
		}
		mem.FinalLN.Gamma = take(hDim)
		mem.FinalLN.Beta = take(hDim)
		mem.Head.W = take(2 * maxIO * hDim)
		mem.Head.B = take(2 * maxIO)
	}
}

// LoadResNetCheckpointGZReader streams a gzip-compressed ResNetCheckpoint from r
// using a pooled klauspost gzip reader and pooled decompression buffer (avoiding
// intermediate compressed []byte copies on embed.FS or file streams).
func LoadResNetCheckpointGZReader(r io.Reader, compressedSizeHint int) (*ResNetEnsemble, error) {
	gr, err := borrowNeuralGzipReader(r)
	if err != nil {
		return nil, fmt.Errorf("neural: gzip open: %w", err)
	}
	defer releaseNeuralGzipReader(gr)

	capHint := 256 << 10
	if compressedSizeHint > 0 {
		capHint = compressedSizeHint * 3
		if capHint > maxResNetDecompressedBytes {
			capHint = maxResNetDecompressedBytes
		}
	}
	buf := getNeuralDecompBuf(capHint, maxResNetDecompressedBytes)
	defer putNeuralDecompBuf(buf)

	if _, err := buf.ReadFrom(io.LimitReader(gr, maxResNetDecompressedBytes+1)); err != nil {
		return nil, fmt.Errorf("neural: gzip read: %w", err)
	}
	if buf.Len() > maxResNetDecompressedBytes {
		return nil, fmt.Errorf("neural: gzip checkpoint exceeds %d bytes", maxResNetDecompressedBytes)
	}
	return LoadResNetCheckpoint(buf.Bytes())
}

// LoadAeroCheckpointGZReader streams a gzip-compressed unified AeroCheckpoint from r
// using a pooled klauspost gzip reader and pooled decompression buffer.
func LoadAeroCheckpointGZReader(r io.Reader, compressedSizeHint int) (*AeroModel, error) {
	gr, err := borrowNeuralGzipReader(r)
	if err != nil {
		return nil, fmt.Errorf("neural: gzip aero checkpoint: %w", err)
	}
	defer releaseNeuralGzipReader(gr)

	capHint := 512 << 10
	if compressedSizeHint > 0 {
		capHint = compressedSizeHint * 3
		if capHint > maxAeroDecompressedBytes {
			capHint = maxAeroDecompressedBytes
		}
	}
	buf := getNeuralDecompBuf(capHint, maxAeroDecompressedBytes)
	defer putNeuralDecompBuf(buf)

	if _, err := buf.ReadFrom(io.LimitReader(gr, maxAeroDecompressedBytes+1)); err != nil {
		return nil, fmt.Errorf("neural: read gzip aero checkpoint: %w", err)
	}
	if buf.Len() > maxAeroDecompressedBytes {
		return nil, fmt.Errorf("neural: gzip aero checkpoint exceeds %d bytes", maxAeroDecompressedBytes)
	}
	return LoadAeroCheckpoint(buf.Bytes())
}
