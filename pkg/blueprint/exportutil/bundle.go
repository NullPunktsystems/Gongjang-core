// Package exportutil writes deterministic multi-file CAD/EDA export bundles
// (directory trees and Deflate ZIP archives) with safeio path validation,
// atomic writes, and sorted SHA-256 manifests.
package exportutil

import (
	"github.com/klauspost/compress/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/NullPunktsystems/Gongjang-core/pkg/safeio"
)

// FixedEpoch is the UTC modification timestamp stamped on every ZIP entry so
// identical bundles produce byte-identical archives across runs and hosts.
var FixedEpoch = time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC)

// Sentinel errors returned by bundle validation.
var (
	ErrDuplicatePath = errors.New("exportutil: duplicate artifact path")
	ErrHashMismatch  = errors.New("exportutil: artifact sha256 mismatch")
)

// Artifact represents a single file inside an export bundle.
// If SHA256 is empty it is computed from Data; if set it is verified against Data.
type Artifact struct {
	RelPath string
	Data    []byte
	SHA256  string
}

// ManifestSummary reports the canonical sorted artifacts and integrity digests
// for a written bundle.
type ManifestSummary struct {
	Artifacts    []Artifact
	ManifestName string
	ManifestPath string
	ManifestHash string
	BundleHash   string
	TotalBytes   int64
}

type zipEntry struct {
	relPath string
	data    []byte
}

type preparedBundle struct {
	artifacts     []Artifact
	manifestName  string
	manifestBytes []byte
	manifestHash  string
	totalBytes    int64
}

// WriteBundleDir validates all artifact paths, writes each artifact atomically
// under outDir via safeio.WriteFileAtomic, writes the sorted SHA-256 manifest
// when manifestName is non-empty, and returns the deterministic ManifestSummary.
func WriteBundleDir(outDir string, artifacts []Artifact, manifestName string) (ManifestSummary, error) {
	prep, err := prepareBundle(artifacts, manifestName)
	if err != nil {
		return ManifestSummary{}, err
	}

	safeOut, err := safeio.EnsureSafeDir(outDir)
	if err != nil {
		return ManifestSummary{}, err
	}

	for _, a := range prep.artifacts {
		target, err := joinContained(safeOut, a.RelPath)
		if err != nil {
			return ManifestSummary{}, err
		}
		if err := safeio.WriteFileAtomic(target, a.Data, safeio.DefaultFilePerm); err != nil {
			return ManifestSummary{}, fmt.Errorf("exportutil: write artifact %q: %w", a.RelPath, err)
		}
	}

	var manifestPath string
	if prep.manifestName != "" {
		manifestPath, err = joinContained(safeOut, prep.manifestName)
		if err != nil {
			return ManifestSummary{}, err
		}
		if err := safeio.WriteFileAtomic(manifestPath, prep.manifestBytes, safeio.DefaultFilePerm); err != nil {
			return ManifestSummary{}, fmt.Errorf("exportutil: write manifest %q: %w", prep.manifestName, err)
		}
	}

	return ManifestSummary{
		Artifacts:    prep.artifacts,
		ManifestName: prep.manifestName,
		ManifestPath: manifestPath,
		ManifestHash: prep.manifestHash,
		BundleHash:   prep.manifestHash,
		TotalBytes:   prep.totalBytes,
	}, nil
}

// WriteBundleZip validates all artifact paths, builds a deterministic Deflate
// ZIP archive (sorted entries, FixedEpoch timestamps, fixed 0644 mode), writes
// it atomically to zipPath via safeio.WriteFileAtomic, and returns the
// deterministic ManifestSummary.
func WriteBundleZip(zipPath string, artifacts []Artifact, manifestName string) (ManifestSummary, error) {
	if err := safeio.ValidateSafePath(zipPath); err != nil {
		return ManifestSummary{}, err
	}
	prep, err := prepareBundle(artifacts, manifestName)
	if err != nil {
		return ManifestSummary{}, err
	}

	entries := make([]zipEntry, 0, len(prep.artifacts)+1)
	for _, a := range prep.artifacts {
		entries = append(entries, zipEntry{relPath: a.RelPath, data: a.Data})
	}
	if prep.manifestName != "" {
		entries = append(entries, zipEntry{relPath: prep.manifestName, data: prep.manifestBytes})
	}
	sort.Slice(entries, func(i, j int) bool {
		return entries[i].relPath < entries[j].relPath
	})

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, e := range entries {
		hdr := &zip.FileHeader{
			Name:     e.relPath,
			Method:   zip.Deflate,
			Modified: FixedEpoch,
		}
		hdr.SetMode(0o644)
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			_ = zw.Close()
			return ManifestSummary{}, fmt.Errorf("exportutil: create zip entry %q: %w", e.relPath, err)
		}
		if _, err := w.Write(e.data); err != nil {
			_ = zw.Close()
			return ManifestSummary{}, fmt.Errorf("exportutil: write zip entry %q: %w", e.relPath, err)
		}
	}
	if err := zw.Close(); err != nil {
		return ManifestSummary{}, fmt.Errorf("exportutil: finalize zip: %w", err)
	}

	if err := safeio.WriteFileAtomic(zipPath, buf.Bytes(), safeio.DefaultFilePerm); err != nil {
		return ManifestSummary{}, fmt.Errorf("exportutil: write zip %q: %w", zipPath, err)
	}

	return ManifestSummary{
		Artifacts:    prep.artifacts,
		ManifestName: prep.manifestName,
		ManifestPath: prep.manifestName,
		ManifestHash: prep.manifestHash,
		BundleHash:   prep.manifestHash,
		TotalBytes:   prep.totalBytes,
	}, nil
}

func prepareBundle(artifacts []Artifact, manifestName string) (preparedBundle, error) {
	seen := make(map[string]struct{}, len(artifacts))
	normalized := make([]Artifact, 0, len(artifacts))
	var totalBytes int64

	for _, a := range artifacts {
		rel, err := validateRelPath(a.RelPath)
		if err != nil {
			return preparedBundle{}, err
		}
		if _, dup := seen[rel]; dup {
			return preparedBundle{}, fmt.Errorf("%w: %q", ErrDuplicatePath, rel)
		}
		seen[rel] = struct{}{}

		actual := sha256Hex(a.Data)
		if trimmed := strings.ToLower(strings.TrimSpace(a.SHA256)); trimmed != "" && trimmed != actual {
			return preparedBundle{}, fmt.Errorf("%w: %q has %s, expected %s", ErrHashMismatch, rel, actual, trimmed)
		}

		dataCopy := make([]byte, len(a.Data))
		copy(dataCopy, a.Data)
		normalized = append(normalized, Artifact{
			RelPath: rel,
			Data:    dataCopy,
			SHA256:  actual,
		})
		totalBytes += int64(len(dataCopy))
	}

	sort.Slice(normalized, func(i, j int) bool {
		return normalized[i].RelPath < normalized[j].RelPath
	})

	var cleanManifest string
	if strings.TrimSpace(manifestName) != "" {
		var err error
		cleanManifest, err = validateRelPath(manifestName)
		if err != nil {
			return preparedBundle{}, fmt.Errorf("exportutil: invalid manifest name: %w", err)
		}
		if _, dup := seen[cleanManifest]; dup {
			return preparedBundle{}, fmt.Errorf("%w: manifest %q collides with artifact", ErrDuplicatePath, cleanManifest)
		}
	}

	var manifestBuf strings.Builder
	for _, a := range normalized {
		manifestBuf.WriteString(a.SHA256)
		manifestBuf.WriteString("  ")
		manifestBuf.WriteString(a.RelPath)
		manifestBuf.WriteByte('\n')
	}
	manifestBytes := []byte(manifestBuf.String())

	return preparedBundle{
		artifacts:     normalized,
		manifestName:  cleanManifest,
		manifestBytes: manifestBytes,
		manifestHash:  sha256Hex(manifestBytes),
		totalBytes:    totalBytes,
	}, nil
}

func validateRelPath(raw string) (string, error) {
	if err := safeio.ValidateSafePath(raw); err != nil {
		return "", err
	}
	if strings.ContainsRune(raw, '\\') {
		return "", fmt.Errorf("%w: backslash in relative path %q", safeio.ErrUnsafePath, raw)
	}
	if strings.HasPrefix(raw, "/") || filepath.IsAbs(raw) || isWindowsAbs(raw) {
		return "", fmt.Errorf("%w: absolute path %q", safeio.ErrUnsafePath, raw)
	}
	if strings.HasSuffix(raw, "/") {
		return "", fmt.Errorf("%w: trailing slash in relative path %q", safeio.ErrUnsafePath, raw)
	}
	cleaned := path.Clean(raw)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.HasPrefix(cleaned, "/") {
		return "", fmt.Errorf("%w: invalid relative path %q", safeio.ErrUnsafePath, raw)
	}
	return cleaned, nil
}

func isWindowsAbs(p string) bool {
	if len(p) < 2 {
		return false
	}
	c := p[0]
	return ((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')) && p[1] == ':'
}

func joinContained(baseDir, relPath string) (string, error) {
	target := filepath.Join(baseDir, filepath.FromSlash(relPath))
	rel, err := filepath.Rel(baseDir, target)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("%w: %q escapes %q", safeio.ErrUnsafePath, target, baseDir)
	}
	return target, nil
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
