package colstore

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"hash/crc32"
	"math"
	"strings"
	"testing"
)

func TestColumnStoreRoundTripAndExports(t *testing.T) {
	cs := &ColumnStore{
		Magic:      MagicColStore,
		Schema:     "gongjang.telemetry.v1",
		Provenance: "prov:deadbeef",
		Columns: []Column{
			{Name: "time", Unit: "s", Values: []float64{0.0, 0.1, 0.2, 0.3}},
			{Name: "temp", Unit: "K", Values: []float64{293.15, 300.5, 312.25, 318.0}},
		},
	}

	var bin bytes.Buffer
	if err := Write(&bin, cs); err != nil {
		t.Fatalf("Write failed: %v", err)
	}
	rawBin := append([]byte(nil), bin.Bytes()...)

	got, err := Read(&bin)
	if err != nil {
		t.Fatalf("Read failed: %v", err)
	}
	if got.Provenance != cs.Provenance || got.Schema != cs.Schema || len(got.Columns) != 2 || len(got.Columns[1].Values) != 4 {
		t.Fatalf("round-trip mismatch: %+v", got)
	}
	for i := range cs.Columns[1].Values {
		if math.Float64bits(got.Columns[1].Values[i]) != math.Float64bits(cs.Columns[1].Values[i]) {
			t.Fatalf("bit-exact float mismatch at %d", i)
		}
	}

	// Corrupt header byte -> CRC32C mismatch
	badHdr := append([]byte(nil), rawBin...)
	badHdr[12] ^= 0xff
	if _, err := Read(bytes.NewReader(badHdr)); err == nil {
		t.Fatal("expected header CRC32C error on corrupted header")
	}

	// Corrupt payload byte -> SHA-256 mismatch
	badPay := append([]byte(nil), rawBin...)
	badPay[colStoreHeaderSize+4] ^= 0x01
	if _, err := Read(bytes.NewReader(badPay)); err == nil {
		t.Fatal("expected payload SHA-256 error on corrupted payload")
	}

	// CSV export
	var csvBuf bytes.Buffer
	if err := ExportCSV(&csvBuf, cs); err != nil {
		t.Fatalf("ExportCSV failed: %v", err)
	}
	if !strings.Contains(csvBuf.String(), "time [s],temp [K]") {
		t.Fatalf("unexpected CSV header: %s", csvBuf.String())
	}

	// JSON export
	var jsonBuf bytes.Buffer
	if err := ExportJSON(&jsonBuf, cs); err != nil {
		t.Fatalf("ExportJSON failed: %v", err)
	}
	if !strings.Contains(jsonBuf.String(), `"provenance": "prov:deadbeef"`) {
		t.Fatalf("unexpected JSON output: %s", jsonBuf.String())
	}

	// MATLAB v5 export
	var matBuf bytes.Buffer
	if err := ExportMATLABv5(&matBuf, cs); err != nil {
		t.Fatalf("ExportMATLABv5 failed: %v", err)
	}
	raw := matBuf.Bytes()
	if len(raw) <= 128 || string(raw[126:128]) != "IM" || binary.LittleEndian.Uint16(raw[124:126]) != 0x0100 {
		t.Fatalf("invalid MATLAB v5 header (len=%d)", len(raw))
	}
	if strings.Contains(strings.ToLower(string(raw[:116])), "gongjang") {
		t.Fatalf("MATLAB header leaked internal name: %q", string(raw[:116]))
	}
}

func TestColumnStoreRejectsOverlappingColumns(t *testing.T) {
	payload := make([]byte, 8000)
	hash := sha256.Sum256(payload)
	metas := make([]colMeta, 16)
	for i := range metas {
		metas[i] = colMeta{
			Name:   "dup",
			Offset: colStoreHeaderSize,
			Length: uint64(len(payload)),
		}
	}
	footerBytes, err := json.Marshal(colStoreFooter{
		Schema:     "evil.v1",
		RowCount:   1000,
		Columns:    metas,
		DataSHA256: hex.EncodeToString(hash[:]),
	})
	if err != nil {
		t.Fatalf("marshal footer: %v", err)
	}
	var hdr [colStoreHeaderSize]byte
	copy(hdr[0:8], MagicColStore[:])
	binary.LittleEndian.PutUint32(hdr[8:12], 1)
	binary.LittleEndian.PutUint64(hdr[16:24], uint64(colStoreHeaderSize+len(payload)))
	binary.LittleEndian.PutUint64(hdr[24:32], uint64(len(footerBytes)))
	binary.LittleEndian.PutUint64(hdr[32:40], 1000)
	binary.LittleEndian.PutUint32(hdr[40:44], uint32(len(metas)))
	binary.LittleEndian.PutUint32(hdr[60:64], crc32.Checksum(hdr[0:60], crc32cTable))

	var stream bytes.Buffer
	stream.Write(hdr[:])
	stream.Write(payload)
	stream.Write(footerBytes)

	if _, err := Read(&stream); err == nil {
		t.Fatal("expected overlapping column bounds error (CVE-001)")
	}
}
