// Package tdp bundles a complete, deterministic, SHA-256-verified
// ASME Y14.5 / ISO 128 Engineering Technical Data Package (.zip) archive.
package tdp

import (
	"github.com/klauspost/compress/zip"
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"path"
	"sort"
	"strings"
	"time"

	"github.com/NullPunktsystems/Gongjang-core/pkg/blueprint/standards"
)

func validatePayloadPath(p string) error {
	if p == "" || p == "." {
		return fmt.Errorf("tdp: invalid empty/dot payload path %q", p)
	}
	if strings.ContainsAny(p, "\r\n\x00\\") || strings.HasPrefix(p, "/") {
		return fmt.Errorf("tdp: invalid characters or absolute payload path %q", p)
	}
	if !fs.ValidPath(p) || path.Clean(p) != p {
		return fmt.Errorf("tdp: unsafe payload path %q", p)
	}
	if p == "00_MANIFEST" || strings.HasPrefix(p, "00_MANIFEST/") {
		return fmt.Errorf("tdp: payload path %q collides with reserved 00_MANIFEST/", p)
	}
	return nil
}

const SchemaTDP = "aperture.tdp.v1"

// FileEntry is a single deterministic payload inside the Engineering TDP archive.
type FileEntry struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
	Bytes  int    `json:"bytes"`
}

// Manifest is written to 00_MANIFEST/TDP_MANIFEST.json.
type Manifest struct {
	Schema         string                  `json:"schema"`
	Standard       string                  `json:"standard"`
	AircraftID     string                  `json:"aircraft_id"`
	RevisionID     string                  `json:"revision_id"`
	ProvenanceHash string                  `json:"provenance_hash"`
	ReleaseStatus  standards.ReleaseStatus `json:"release_status"`
	DFMHardBlocks  int                     `json:"dfm_hard_blocks"`
	DFMWarnings    int                     `json:"dfm_warnings"`
	FileCount      int                     `json:"file_count"`
	Files          []FileEntry             `json:"files"`
}

// BundleResult holds the finalized deterministic ZIP bytes, outer SHA-256, and Manifest.
type BundleResult struct {
	ArchiveBytes []byte
	ArchiveSHA   string
	Manifest     Manifest
}

// BuildDeterministicZIP packages all files into a bit-for-bit reproducible
// Engineering TDP ZIP archive with sorted entries, fixed UTC epoch timestamps,
// 00_MANIFEST/SHA256SUMS.txt, 00_MANIFEST/TDP_MANIFEST.json, and optional Ed25519 signature.
func BuildDeterministicZIP(
	aircraftID, revID, provHash string,
	status standards.ReleaseStatus,
	dfmBlocks, dfmWarnings int,
	payload map[string][]byte,
	signingKey ed25519.PrivateKey,
) (*BundleResult, error) {
	paths := make([]string, 0, len(payload))
	for p := range payload {
		if err := validatePayloadPath(p); err != nil {
			return nil, err
		}
		paths = append(paths, p)
	}
	sort.Strings(paths)

	var entries []FileEntry
	var sumsBuf bytes.Buffer
	for _, p := range paths {
		data := payload[p]
		h := sha256.Sum256(data)
		hHex := hex.EncodeToString(h[:])
		entries = append(entries, FileEntry{Path: p, SHA256: hHex, Bytes: len(data)})
		fmt.Fprintf(&sumsBuf, "%s  %s\n", hHex, p)
	}

	manifest := Manifest{
		Schema:         SchemaTDP,
		Standard:       "ASME Y14.5 / ISO 128 Engineering TDP",
		AircraftID:     aircraftID,
		RevisionID:     revID,
		ProvenanceHash: provHash,
		ReleaseStatus:  status,
		DFMHardBlocks:  dfmBlocks,
		DFMWarnings:    dfmWarnings,
		FileCount:      len(entries),
		Files:          entries,
	}
	manifestBytes, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return nil, err
	}

	allFiles := make(map[string][]byte, len(payload)+3)
	for k, v := range payload {
		allFiles[k] = v
	}
	allFiles["00_MANIFEST/TDP_MANIFEST.json"] = manifestBytes
	allFiles["00_MANIFEST/SHA256SUMS.txt"] = sumsBuf.Bytes()
	if len(signingKey) == ed25519.PrivateKeySize {
		sig := ed25519.Sign(signingKey, sumsBuf.Bytes())
		allFiles["00_MANIFEST/TDP_SIGNATURE.ed25519"] = []byte(hex.EncodeToString(sig) + "\n")
	}

	allPaths := make([]string, 0, len(allFiles))
	for p := range allFiles {
		allPaths = append(allPaths, p)
	}
	sort.Strings(allPaths)

	fixedTime := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	var zipBuf bytes.Buffer
	zw := zip.NewWriter(&zipBuf)
	for _, p := range allPaths {
		fh := &zip.FileHeader{
			Name:     p,
			Method:   zip.Deflate,
			Modified: fixedTime,
		}
		fh.SetMode(0o644)
		w, err := zw.CreateHeader(fh)
		if err != nil {
			return nil, err
		}
		if _, err := w.Write(allFiles[p]); err != nil {
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}

	out := zipBuf.Bytes()
	outerSum := sha256.Sum256(out)
	return &BundleResult{
		ArchiveBytes: out,
		ArchiveSHA:   hex.EncodeToString(outerSum[:]),
		Manifest:     manifest,
	}, nil
}

const (
	maxTDPEntryBytes int64 = 64 << 20  // 64 MiB per zip entry
	maxTDPTotalBytes int64 = 256 << 20 // 256 MiB total decompressed archive payload
)

func readBoundedZipEntry(rc io.Reader, name string, maxEntry int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(rc, maxEntry+1))
	if err != nil {
		return nil, fmt.Errorf("tdp: read archive entry %q: %w", name, err)
	}
	if int64(len(data)) > maxEntry {
		return nil, fmt.Errorf("tdp: archive entry %q exceeds %d byte limit", name, maxEntry)
	}
	return data, nil
}

// AppendToDeterministicZIP merges extra payload files into an existing deterministic
// Engineering TDP archive and re-signs the manifest and SHA-256 sums deterministically.
func AppendToDeterministicZIP(
	existing *BundleResult,
	extra map[string][]byte,
	signingKey ed25519.PrivateKey,
) (*BundleResult, error) {
	if existing == nil {
		return nil, fmt.Errorf("tdp: nil existing BundleResult")
	}
	if len(extra) == 0 {
		return existing, nil
	}

	zr, err := zip.NewReader(bytes.NewReader(existing.ArchiveBytes), int64(len(existing.ArchiveBytes)))
	if err != nil {
		return nil, fmt.Errorf("tdp: read existing archive: %w", err)
	}

	payload := make(map[string][]byte, len(zr.File)+len(extra))
	var totalBytes int64
	for _, f := range zr.File {
		if strings.HasPrefix(f.Name, "00_MANIFEST/") || f.Name == "00_MANIFEST" {
			continue
		}
		if f.UncompressedSize64 > uint64(maxTDPEntryBytes) {
			return nil, fmt.Errorf("tdp: archive entry %q declared size %d exceeds %d byte limit", f.Name, f.UncompressedSize64, maxTDPEntryBytes)
		}
		rc, err := f.Open()
		if err != nil {
			return nil, fmt.Errorf("tdp: open archive entry %q: %w", f.Name, err)
		}
		data, readErr := readBoundedZipEntry(rc, f.Name, maxTDPEntryBytes)
		closeErr := rc.Close()
		if readErr != nil {
			return nil, readErr
		}
		if closeErr != nil {
			return nil, fmt.Errorf("tdp: close archive entry %q: %w", f.Name, closeErr)
		}
		totalBytes += int64(len(data))
		if totalBytes > maxTDPTotalBytes {
			return nil, fmt.Errorf("tdp: archive decompressed payload exceeds %d byte limit", maxTDPTotalBytes)
		}
		payload[f.Name] = data
	}

	for k, v := range extra {
		if err := validatePayloadPath(k); err != nil {
			return nil, err
		}
		payload[k] = v
	}

	mf := existing.Manifest
	return BuildDeterministicZIP(
		mf.AircraftID,
		mf.RevisionID,
		mf.ProvenanceHash,
		mf.ReleaseStatus,
		mf.DFMHardBlocks,
		mf.DFMWarnings,
		payload,
		signingKey,
	)
}
