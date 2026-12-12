package userplugin

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/NullPunktsystems/Gongjang-core/pkg/safeio"
)

const (
	maxPluginZipFiles      = 256
	maxPluginZipTotalBytes = 16 << 20 // 16 MiB decompressed cap
	maxPluginZipEntryBytes = 8 << 20  // 8 MiB per entry
)

var deterministicZipTime = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

// ExportPluginZip validates pluginDir (manifest + entrypoint SHA-256) and writes
// a deterministic offline ZIP bundle to zipPath, returning the bundle's lowercase
// hex SHA-256 digest. Symlinks and hidden runtime state files (.config.json) are
// excluded.
func ExportPluginZip(pluginDir, zipPath string) (string, error) {
	if err := safeio.ValidateSafePath(pluginDir); err != nil {
		return "", fmt.Errorf("userplugin export: invalid pluginDir: %w", err)
	}
	if err := safeio.RejectSymlinkAncestors(pluginDir); err != nil {
		return "", fmt.Errorf("userplugin export: %w", err)
	}
	if err := safeio.ValidateSafePath(zipPath); err != nil {
		return "", fmt.Errorf("userplugin export: invalid zipPath: %w", err)
	}
	if err := safeio.RejectSymlinkAncestors(zipPath); err != nil {
		return "", fmt.Errorf("userplugin export: %w", err)
	}

	absDir, err := filepath.Abs(filepath.Clean(pluginDir))
	if err != nil {
		return "", fmt.Errorf("userplugin export: resolve pluginDir: %w", err)
	}

	// Validate plugin.json and entrypoint integrity before packaging.
	manRaw, err := safeio.ReadFileBounded(filepath.Join(absDir, "plugin.json"), 1<<20)
	if err != nil {
		return "", fmt.Errorf("userplugin export: read plugin.json: %w", err)
	}
	var man Manifest
	if err := json.Unmarshal(manRaw, &man); err != nil {
		return "", fmt.Errorf("%w: parse plugin.json: %v", ErrInvalidManifest, err)
	}
	if err := man.Validate(); err != nil {
		return "", err
	}
	if man.Runtime != RuntimeBuiltin {
		entryPath, err := ResolveEntrypoint(absDir, man.Entrypoint)
		if err != nil {
			return "", err
		}
		if err := VerifyEntrypointSHA256(entryPath, man.SHA256); err != nil {
			return "", err
		}
	}

	// Collect regular files deterministically.
	type fileItem struct {
		rel  string
		abs  string
		mode fs.FileMode
	}
	var items []fileItem
	var totalBytes int64
	walkErr := filepath.WalkDir(absDir, func(p string, d fs.DirEntry, wErr error) error {
		if wErr != nil {
			return wErr
		}
		if p == absDir {
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("userplugin export: symlink rejected at %q", p)
		}
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		if d.Name() == ".config.json" {
			return nil
		}
		rel, err := filepath.Rel(absDir, p)
		if err != nil {
			return err
		}
		relSlash := filepath.ToSlash(rel)
		if err := validateZipRelPath(relSlash); err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if info.Size() > maxPluginZipEntryBytes {
			return fmt.Errorf("userplugin export: %q exceeds %d bytes", relSlash, maxPluginZipEntryBytes)
		}
		totalBytes += info.Size()
		if totalBytes > maxPluginZipTotalBytes {
			return fmt.Errorf("userplugin export: bundle exceeds %d bytes", maxPluginZipTotalBytes)
		}
		if len(items) >= maxPluginZipFiles {
			return fmt.Errorf("userplugin export: exceeds %d file limit", maxPluginZipFiles)
		}
		items = append(items, fileItem{rel: relSlash, abs: p, mode: info.Mode()})
		return nil
	})
	if walkErr != nil {
		return "", walkErr
	}
	sort.Slice(items, func(i, j int) bool { return items[i].rel < items[j].rel })

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, it := range items {
		data, err := safeio.ReadFileBounded(it.abs, maxPluginZipEntryBytes)
		if err != nil {
			_ = zw.Close()
			return "", err
		}
		perm := fs.FileMode(0o644)
		if it.mode&0o111 != 0 {
			perm = 0o755
		}
		hdr := &zip.FileHeader{
			Name:     it.rel,
			Method:   zip.Deflate,
			Modified: deterministicZipTime,
		}
		hdr.SetMode(perm)
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			_ = zw.Close()
			return "", err
		}
		if _, err := w.Write(data); err != nil {
			_ = zw.Close()
			return "", err
		}
	}
	if err := zw.Close(); err != nil {
		return "", fmt.Errorf("userplugin export: finalize zip: %w", err)
	}

	zipBytes := buf.Bytes()
	sum := sha256.Sum256(zipBytes)
	digest := hex.EncodeToString(sum[:])

	if _, err := safeio.EnsureSafeDir(filepath.Dir(zipPath)); err != nil {
		return "", fmt.Errorf("userplugin export: ensure zip dir: %w", err)
	}
	if err := safeio.WriteFileAtomic(zipPath, zipBytes, 0o600); err != nil {
		return "", fmt.Errorf("userplugin export: write zip: %w", err)
	}
	return digest, nil
}

// InstallPluginZip verifies an offline plugin ZIP bundle in memory (strict
// Zip-Slip/symlink/traversal defense, plugin.json Manifest.Validate(), and
// entrypoint SHA-256 verification) before atomically extracting it into
// filepath.Join(targetParentDir, manifest.ID) via safeio.
func InstallPluginZip(zipPath, targetParentDir string) (string, error) {
	if err := safeio.ValidateSafePath(zipPath); err != nil {
		return "", fmt.Errorf("userplugin install: invalid zipPath: %w", err)
	}
	if err := safeio.RejectSymlinkAncestors(zipPath); err != nil {
		return "", fmt.Errorf("userplugin install: %w", err)
	}
	if err := safeio.ValidateSafePath(targetParentDir); err != nil {
		return "", fmt.Errorf("userplugin install: invalid targetParentDir: %w", err)
	}
	if err := safeio.RejectSymlinkAncestors(targetParentDir); err != nil {
		return "", fmt.Errorf("userplugin install: %w", err)
	}

	raw, err := safeio.ReadFileBounded(zipPath, maxPluginZipTotalBytes)
	if err != nil {
		return "", fmt.Errorf("userplugin install: read zip: %w", err)
	}
	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return "", fmt.Errorf("userplugin install: open zip: %w", err)
	}
	if len(zr.File) == 0 {
		return "", fmt.Errorf("%w: empty plugin zip", ErrInvalidManifest)
	}
	if len(zr.File) > maxPluginZipFiles {
		return "", fmt.Errorf("userplugin install: zip exceeds %d entries", maxPluginZipFiles)
	}

	entries := make(map[string][]byte, len(zr.File))
	execEntries := make(map[string]bool, len(zr.File))
	var totalBytes int64
	for _, f := range zr.File {
		if f.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("userplugin install: symlink entry rejected: %q", f.Name)
		}
		if err := validateZipRelPath(f.Name); err != nil {
			return "", fmt.Errorf("userplugin install: %w", err)
		}
		if f.FileInfo().IsDir() {
			continue
		}
		cleanRel := path.Clean(strings.ReplaceAll(f.Name, "\\", "/"))
		if _, dup := entries[cleanRel]; dup {
			return "", fmt.Errorf("userplugin install: duplicate zip entry %q", cleanRel)
		}
		rc, err := f.Open()
		if err != nil {
			return "", fmt.Errorf("userplugin install: open entry %q: %w", cleanRel, err)
		}
		data, rErr := io.ReadAll(io.LimitReader(rc, maxPluginZipEntryBytes+1))
		_ = rc.Close()
		if rErr != nil {
			return "", fmt.Errorf("userplugin install: read entry %q: %w", cleanRel, rErr)
		}
		if int64(len(data)) > maxPluginZipEntryBytes {
			return "", fmt.Errorf("userplugin install: entry %q exceeds %d bytes", cleanRel, maxPluginZipEntryBytes)
		}
		totalBytes += int64(len(data))
		if totalBytes > maxPluginZipTotalBytes {
			return "", fmt.Errorf("userplugin install: decompressed zip exceeds %d bytes", maxPluginZipTotalBytes)
		}
		entries[cleanRel] = data
		execEntries[cleanRel] = f.Mode()&0o111 != 0
	}

	manBytes, ok := entries["plugin.json"]
	if !ok {
		return "", fmt.Errorf("%w: zip missing root plugin.json", ErrInvalidManifest)
	}
	var man Manifest
	if err := json.Unmarshal(manBytes, &man); err != nil {
		return "", fmt.Errorf("%w: parse plugin.json: %v", ErrInvalidManifest, err)
	}
	if err := man.Validate(); err != nil {
		return "", err
	}
	if man.Runtime != RuntimeBuiltin {
		entryRel := path.Clean(strings.ReplaceAll(man.Entrypoint, "\\", "/"))
		entryData, exists := entries[entryRel]
		if !exists {
			return "", fmt.Errorf("%w: zip missing entrypoint %q", ErrInvalidManifest, entryRel)
		}
		if expected := strings.TrimSpace(man.SHA256); expected != "" {
			sum := sha256.Sum256(entryData)
			got := hex.EncodeToString(sum[:])
			if !strings.EqualFold(got, expected) {
				return "", fmt.Errorf("%w: entrypoint %q got %s, want %s", ErrIntegrityFailed, entryRel, got, expected)
			}
		}
	}

	absParent, err := filepath.Abs(filepath.Clean(targetParentDir))
	if err != nil {
		return "", fmt.Errorf("userplugin install: resolve targetParentDir: %w", err)
	}
	installDir := filepath.Join(absParent, man.ID)
	relInstall, err := filepath.Rel(absParent, installDir)
	if err != nil || relInstall == ".." || strings.HasPrefix(relInstall, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("%w: unsafe plugin install dir for %q", ErrInvalidManifest, man.ID)
	}
	if _, err := safeio.EnsureSafeDir(installDir); err != nil {
		return "", fmt.Errorf("userplugin install: create dir: %w", err)
	}

	keys := make([]string, 0, len(entries))
	for k := range entries {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	for _, relPath := range keys {
		dst := filepath.Clean(filepath.Join(installDir, filepath.FromSlash(relPath)))
		relCheck, err := filepath.Rel(installDir, dst)
		if err != nil || relCheck == ".." || strings.HasPrefix(relCheck, ".."+string(filepath.Separator)) {
			return "", fmt.Errorf("userplugin install: entry %q escapes install dir", relPath)
		}
		if _, err := safeio.EnsureSafeDir(filepath.Dir(dst)); err != nil {
			return "", fmt.Errorf("userplugin install: ensure parent dir for %q: %w", relPath, err)
		}
		perm := fs.FileMode(0o600)
		if execEntries[relPath] {
			perm = 0o700
		}
		if err := safeio.WriteFileAtomic(dst, entries[relPath], perm); err != nil {
			return "", fmt.Errorf("userplugin install: write %q: %w", relPath, err)
		}
	}

	return installDir, nil
}

func validateZipRelPath(raw string) error {
	if raw == "" || strings.ContainsRune(raw, 0) {
		return errors.New("empty or NUL zip entry path")
	}
	norm := strings.ReplaceAll(raw, "\\", "/")
	if strings.HasPrefix(norm, "/") || filepath.IsAbs(raw) {
		return fmt.Errorf("absolute zip entry rejected: %q", raw)
	}
	if len(norm) >= 2 && norm[1] == ':' {
		return fmt.Errorf("drive-prefixed zip entry rejected: %q", raw)
	}
	for _, seg := range strings.Split(norm, "/") {
		if seg == ".." {
			return fmt.Errorf("zip-slip traversal entry rejected: %q", raw)
		}
	}
	if err := safeio.ValidateSafePath(norm); err != nil {
		return fmt.Errorf("unsafe zip entry %q: %w", raw, err)
	}
	return nil
}
