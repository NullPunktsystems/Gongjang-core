package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/NullPunktsystems/Gongjang-core/pkg/safeio"
	"github.com/NullPunktsystems/Gongjang-core/pkg/vault"
)

const (
	// 96 MiB accommodates base64-encoded vault.MaxFileSize (64 MiB bucket -> ~85.4 MiB JSON).
	maxVaultBodyBytes         = 96 << 20
	defaultMaxVaultsPerUser   = 64
	defaultMaxTotalVaultBytes = 512 << 20
)

type vaultDiskMeta struct {
	VaultID       string                `json:"vault_id"`
	OwnerID       string                `json:"owner_id"`
	Collaborators []string              `json:"collaborators,omitempty"`
	Revision      int64                 `json:"revision"`
	HeadCommitID  string                `json:"head_commit_id,omitempty"`
	Branches      map[string]string     `json:"branches,omitempty"`
	Commits       []vaultCommitDiskMeta `json:"commits,omitempty"`
	BucketSize    uint32                `json:"bucket_size"`
	BlobBytes     int                   `json:"blob_bytes"`
	UpdatedAt     time.Time             `json:"updated_at"`
}

// BlindVaultSummary holds non-sensitive operational metadata for a stored encrypted vault.
type BlindVaultSummary struct {
	VaultID      string    `json:"vault_id"`
	Revision     int64     `json:"revision"`
	HeadCommitID string    `json:"head_commit_id,omitempty"`
	BucketSize   uint32    `json:"bucket_size"`
	BlobBytes    int       `json:"blob_bytes"`
	UpdatedAt    time.Time `json:"updated_at"`
}

// BlindVaultRecord stores an opaque client-encrypted vault blob and its revision metadata.
type BlindVaultRecord struct {
	VaultID       string                           `json:"vault_id"`
	OwnerID       string                           `json:"-"`
	Collaborators map[string]struct{}              `json:"-"`
	Commits       map[string]*EncryptedVaultCommit `json:"-"`
	Branches      map[string]string                `json:"-"`
	Revision      int64                            `json:"revision"`
	HeadCommitID  string                           `json:"head_commit_id,omitempty"`
	BucketSize    uint32                           `json:"bucket_size"`
	BlobBytes     int                              `json:"blob_bytes"`
	Ciphertext    []byte                           `json:"ciphertext,omitempty"`
	UpdatedAt     time.Time                        `json:"updated_at"`
}

// CreateBlindVaultRequest is the payload for POST /api/v1/vaults.
type CreateBlindVaultRequest struct {
	Ciphertext []byte `json:"ciphertext"`
}

// UpdateBlindVaultRequest is the payload for PUT /api/v1/vaults/{id}.
type UpdateBlindVaultRequest struct {
	ExpectedRevision int64  `json:"expected_revision"`
	Ciphertext       []byte `json:"ciphertext"`
}

func (r *BlindVaultRecord) summary() BlindVaultSummary {
	return BlindVaultSummary{
		VaultID:      r.VaultID,
		Revision:     r.Revision,
		HeadCommitID: r.HeadCommitID,
		BucketSize:   r.BucketSize,
		BlobBytes:    r.BlobBytes,
		UpdatedAt:    r.UpdatedAt,
	}
}

// isValidVaultID reports whether id matches ^vlt_[0-9a-f]{32}$.
func isValidVaultID(id string) bool {
	if len(id) != 36 || !strings.HasPrefix(id, "vlt_") {
		return false
	}
	for i := 4; i < len(id); i++ {
		c := id[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func (s *Server) vaultFormat() vault.Format {
	if s.cfg.VaultFormat != nil {
		return *s.cfg.VaultFormat
	}
	return vault.DefaultFormat
}

func (s *Server) vaultsDir() string {
	return filepath.Join(s.cfg.DataDir, "vaults")
}

func (s *Server) loadPersistedVaults() error {
	if s.cfg.DataDir == "" {
		return nil
	}
	dir := s.vaultsDir()
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("server: read vaults dir: %w", err)
	}

	vfmt := s.vaultFormat()
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".vault") {
			continue
		}
		id := strings.TrimSuffix(entry.Name(), ".vault")
		if !isValidVaultID(id) {
			continue
		}

		vaultPath := filepath.Join(dir, entry.Name())
		blob, err := safeio.ReadFileBounded(vaultPath, int64(vault.MaxFileSize))
		if err != nil {
			continue
		}
		hdr, err := vfmt.ParseHeader(blob)
		if err != nil {
			continue
		}

		rec := &BlindVaultRecord{
			VaultID:       id,
			Collaborators: make(map[string]struct{}),
			Commits:       make(map[string]*EncryptedVaultCommit),
			Branches:      make(map[string]string),
			Revision:      1,
			BucketSize:    hdr.BucketSize,
			BlobBytes:     len(blob),
			Ciphertext:    blob,
			UpdatedAt:     time.Now().UTC(),
		}
		if fi, statErr := entry.Info(); statErr == nil {
			rec.UpdatedAt = fi.ModTime().UTC()
		}

		metaPath := filepath.Join(dir, id+".meta.json")
		rawMeta, metaErr := safeio.ReadFileBounded(metaPath, 16<<20)
		if metaErr != nil {
			continue
		}
		var meta vaultDiskMeta
		if err := json.Unmarshal(rawMeta, &meta); err != nil || strings.TrimSpace(meta.OwnerID) == "" {
			continue
		}
		rec.OwnerID = meta.OwnerID
		for _, uid := range meta.Collaborators {
			if isValidCollaboratorID(uid) && uid != rec.OwnerID {
				rec.Collaborators[uid] = struct{}{}
			}
		}
		if meta.Revision > 0 {
			rec.Revision = meta.Revision
		}
		if !meta.UpdatedAt.IsZero() {
			rec.UpdatedAt = meta.UpdatedAt.UTC()
		}
		cdir := s.vaultCommitsDir(id)
		for _, cm := range meta.Commits {
			if !isValidCommitID(cm.CommitID) || !isValidBranchName(cm.Branch) {
				continue
			}
			cBlob, cErr := safeio.ReadFileBounded(filepath.Join(cdir, cm.CommitID+".vault"), int64(vault.MaxFileSize))
			if cErr != nil {
				continue
			}
			cHdr, hErr := vfmt.ParseHeader(cBlob)
			if hErr != nil {
				continue
			}
			parents := make([]string, len(cm.ParentIDs))
			copy(parents, cm.ParentIDs)
			rec.Commits[cm.CommitID] = &EncryptedVaultCommit{
				CommitID:   cm.CommitID,
				ParentIDs:  parents,
				Branch:     cm.Branch,
				BucketSize: cHdr.BucketSize,
				BlobBytes:  len(cBlob),
				Ciphertext: cBlob,
				CreatedAt:  cm.CreatedAt.UTC(),
			}
		}
		for bName, headID := range meta.Branches {
			if isValidBranchName(bName) {
				if _, ok := rec.Commits[headID]; ok {
					rec.Branches[bName] = headID
				}
			}
		}
		if headID, ok := rec.Branches["main"]; ok {
			rec.HeadCommitID = headID
		}

		if len(rec.Commits) == 0 || rec.Branches["main"] == "" {
			rec.initRootCommit(rec.BucketSize, rec.Ciphertext, rec.UpdatedAt)
			_ = s.persistVaultCommitLocked(id, rec.Commits[rec.HeadCommitID])
		}

		s.vaults[id] = rec
	}
	return nil
}

func (s *Server) persistVaultLocked(rec *BlindVaultRecord) error {
	if s.cfg.DataDir == "" || rec == nil {
		return nil
	}
	dir := s.vaultsDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("server: create vaults dir: %w", err)
	}

	vaultPath := filepath.Join(dir, rec.VaultID+".vault")
	prevVaultBytes, hadPrevVault := readOptionalFile(vaultPath, int64(vault.MaxFileSize))

	commitMetas := make([]vaultCommitDiskMeta, 0, len(rec.Commits))
	for _, c := range rec.Commits {
		parents := make([]string, len(c.ParentIDs))
		copy(parents, c.ParentIDs)
		commitMetas = append(commitMetas, vaultCommitDiskMeta{
			CommitID:   c.CommitID,
			ParentIDs:  parents,
			Branch:     c.Branch,
			BucketSize: c.BucketSize,
			BlobBytes:  c.BlobBytes,
			CreatedAt:  c.CreatedAt,
		})
	}
	sort.Slice(commitMetas, func(i, j int) bool {
		return commitMetas[i].CommitID < commitMetas[j].CommitID
	})
	branchesCopy := make(map[string]string, len(rec.Branches))
	for k, v := range rec.Branches {
		branchesCopy[k] = v
	}

	metaBytes, err := json.Marshal(vaultDiskMeta{
		VaultID:       rec.VaultID,
		OwnerID:       rec.OwnerID,
		Collaborators: rec.collaboratorList(),
		Revision:      rec.Revision,
		HeadCommitID:  rec.HeadCommitID,
		Branches:      branchesCopy,
		Commits:       commitMetas,
		BucketSize:    rec.BucketSize,
		BlobBytes:     rec.BlobBytes,
		UpdatedAt:     rec.UpdatedAt,
	})
	if err != nil {
		return fmt.Errorf("server: marshal vault metadata: %w", err)
	}

	if err := safeio.WriteFileAtomic(vaultPath, rec.Ciphertext, 0o600); err != nil {
		return err
	}
	metaPath := filepath.Join(dir, rec.VaultID+".meta.json")
	if err := safeio.WriteFileAtomic(metaPath, metaBytes, 0o600); err != nil {
		if hadPrevVault {
			_ = safeio.WriteFileAtomic(vaultPath, prevVaultBytes, 0o600)
		} else {
			_ = os.Remove(vaultPath)
		}
		return err
	}
	return nil
}

func readOptionalFile(path string, maxBytes int64) ([]byte, bool) {
	b, err := safeio.ReadFileBounded(path, maxBytes)
	if err != nil {
		return nil, false
	}
	return b, true
}

func (s *Server) removePersistedVaultCommitLocked(vaultID, commitID string) {
	if s.cfg.DataDir == "" || !isValidVaultID(vaultID) || !isValidCommitID(commitID) {
		return
	}
	_ = os.Remove(filepath.Join(s.vaultCommitsDir(vaultID), commitID+".vault"))
}

func (s *Server) removePersistedVaultLocked(id string) error {
	if s.cfg.DataDir == "" {
		return nil
	}
	dir := s.vaultsDir()
	var errs []error
	for _, name := range []string{id + ".vault", id + ".meta.json"} {
		err := os.Remove(filepath.Join(dir, name))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	if err := os.RemoveAll(s.vaultCommitsDir(id)); err != nil && !errors.Is(err, os.ErrNotExist) {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

func (s *Server) maxVaultsPerUser() int {
	if s.cfg.MaxVaultsPerUser > 0 {
		return s.cfg.MaxVaultsPerUser
	}
	return defaultMaxVaultsPerUser
}

func (s *Server) maxTotalVaultBytes() int64 {
	if s.cfg.MaxTotalVaultBytes > 0 {
		return s.cfg.MaxTotalVaultBytes
	}
	return defaultMaxTotalVaultBytes
}

func (s *Server) vaultUsageLocked(ownerID string) (userCount int, totalBytes int64) {
	for _, rec := range s.vaults {
		totalBytes += rec.totalStoredBytes()
		if rec.OwnerID == ownerID {
			userCount++
		}
	}
	return userCount, totalBytes
}

func (s *Server) handleCreateVault(w http.ResponseWriter, r *http.Request, sess *Session) {
	if !sess.User.Role.CanMutate() {
		writeAPIError(w, http.StatusForbidden, "forbidden", fmt.Sprintf("role %q cannot create vaults", sess.User.Role))
		return
	}

	var req CreateBlindVaultRequest
	if err := decodeVaultJSON(r, &req); err != nil {
		writeAPIError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}

	hdr, err := s.vaultFormat().ParseHeader(req.Ciphertext)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_vault", "ciphertext must be a valid encrypted vault blob")
		return
	}

	vaultID, err := randomHexToken("vlt_", 16)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "failed to generate vault id")
		return
	}

	now := time.Now().UTC()
	rec := &BlindVaultRecord{
		VaultID:       vaultID,
		OwnerID:       sess.User.ID,
		Collaborators: make(map[string]struct{}),
		Revision:      1,
		BucketSize:    hdr.BucketSize,
		BlobBytes:     len(req.Ciphertext),
		Ciphertext:    bytes.Clone(req.Ciphertext),
		UpdatedAt:     now,
	}
	rec.initRootCommit(hdr.BucketSize, rec.Ciphertext, now)

	s.vaultsMu.Lock()
	userCount, totalBytes := s.vaultUsageLocked(sess.User.ID)
	maxPerUser := s.maxVaultsPerUser()
	maxTotalBytes := s.maxTotalVaultBytes()
	if userCount >= maxPerUser {
		s.vaultsMu.Unlock()
		writeAPIError(w, http.StatusTooManyRequests, "vault_quota_exceeded", fmt.Sprintf("user vault limit (%d) reached", maxPerUser))
		return
	}
	if totalBytes+int64(rec.BlobBytes) > maxTotalBytes {
		s.vaultsMu.Unlock()
		writeAPIError(w, http.StatusInsufficientStorage, "vault_storage_limit", "server vault storage quota exceeded")
		return
	}
	if err := s.persistVaultCommitLocked(vaultID, rec.Commits[rec.HeadCommitID]); err != nil {
		s.vaultsMu.Unlock()
		writeAPIError(w, http.StatusInternalServerError, "persist_failed", "failed to persist vault root commit")
		return
	}
	if err := s.persistVaultLocked(rec); err != nil {
		_ = s.removePersistedVaultLocked(vaultID)
		s.vaultsMu.Unlock()
		writeAPIError(w, http.StatusInternalServerError, "persist_failed", "failed to persist vault")
		return
	}
	s.vaults[vaultID] = rec
	s.vaultsMu.Unlock()

	writeJSON(w, http.StatusCreated, BlindVaultRecord{
		VaultID:      rec.VaultID,
		Revision:     rec.Revision,
		HeadCommitID: rec.HeadCommitID,
		BucketSize:   rec.BucketSize,
		BlobBytes:    rec.BlobBytes,
		UpdatedAt:    rec.UpdatedAt,
	})
}

func (s *Server) handleListVaults(w http.ResponseWriter, r *http.Request, sess *Session) {
	s.vaultsMu.RLock()
	list := make([]BlindVaultSummary, 0)
	for _, rec := range s.vaults {
		if !rec.canAccess(sess.User.ID) {
			continue
		}
		list = append(list, rec.summary())
	}
	s.vaultsMu.RUnlock()

	sort.Slice(list, func(i, j int) bool {
		if !list[i].UpdatedAt.Equal(list[j].UpdatedAt) {
			return list[i].UpdatedAt.After(list[j].UpdatedAt)
		}
		return list[i].VaultID < list[j].VaultID
	})

	writeJSON(w, http.StatusOK, map[string]any{"vaults": list})
}

func (s *Server) handleGetVault(w http.ResponseWriter, r *http.Request, sess *Session) {
	id := r.PathValue("id")
	if !isValidVaultID(id) {
		writeAPIError(w, http.StatusBadRequest, "invalid_vault_id", "invalid vault id format")
		return
	}

	s.vaultsMu.RLock()
	rec, ok := s.vaults[id]
	if !ok || !rec.canAccess(sess.User.ID) {
		s.vaultsMu.RUnlock()
		writeAPIError(w, http.StatusNotFound, "not_found", fmt.Sprintf("vault %q not found", id))
		return
	}
	out := BlindVaultRecord{
		VaultID:      rec.VaultID,
		Revision:     rec.Revision,
		HeadCommitID: rec.HeadCommitID,
		BucketSize:   rec.BucketSize,
		BlobBytes:    rec.BlobBytes,
		Ciphertext:   bytes.Clone(rec.Ciphertext),
		UpdatedAt:    rec.UpdatedAt,
	}
	s.vaultsMu.RUnlock()

	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleUpdateVault(w http.ResponseWriter, r *http.Request, sess *Session) {
	if !sess.User.Role.CanMutate() {
		writeAPIError(w, http.StatusForbidden, "forbidden", fmt.Sprintf("role %q cannot update vaults", sess.User.Role))
		return
	}

	id := r.PathValue("id")
	if !isValidVaultID(id) {
		writeAPIError(w, http.StatusBadRequest, "invalid_vault_id", "invalid vault id format")
		return
	}

	var req UpdateBlindVaultRequest
	if err := decodeVaultJSON(r, &req); err != nil {
		writeAPIError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}

	hdr, err := s.vaultFormat().ParseHeader(req.Ciphertext)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_vault", "ciphertext must be a valid encrypted vault blob")
		return
	}

	s.vaultsMu.Lock()
	cur, ok := s.vaults[id]
	if !ok || !cur.canAccess(sess.User.ID) {
		s.vaultsMu.Unlock()
		writeAPIError(w, http.StatusNotFound, "not_found", fmt.Sprintf("vault %q not found", id))
		return
	}
	if req.ExpectedRevision != cur.Revision {
		curRev := cur.Revision
		s.vaultsMu.Unlock()
		writeAPIError(
			w,
			http.StatusConflict,
			"revision_conflict",
			fmt.Sprintf("stale expected_revision %d; current revision is %d", req.ExpectedRevision, curRev),
		)
		return
	}

	now := time.Now().UTC()
	parentIDs := []string{}
	if headID := cur.Branches["main"]; headID != "" {
		parentIDs = []string{headID}
	}
	commit := newEncryptedVaultCommit(parentIDs, "main", hdr.BucketSize, req.Ciphertext, now)
	_, commitExisted := cur.Commits[commit.CommitID]
	if !commitExisted {
		if len(cur.Commits)+1 > s.maxCommitsPerVault() {
			s.vaultsMu.Unlock()
			writeAPIError(w, http.StatusTooManyRequests, "vault_commit_quota_exceeded", "vault commit limit reached")
			return
		}
		_, totalBytes := s.vaultUsageLocked(sess.User.ID)
		if totalBytes+int64(len(req.Ciphertext)) > s.maxTotalVaultBytes() {
			s.vaultsMu.Unlock()
			writeAPIError(w, http.StatusInsufficientStorage, "vault_storage_limit", "server vault storage quota exceeded")
			return
		}
		if err := s.persistVaultCommitLocked(id, commit); err != nil {
			s.vaultsMu.Unlock()
			writeAPIError(w, http.StatusInternalServerError, "persist_failed", "failed to persist vault commit")
			return
		}
	}

	prevMainHead, hadMain := cur.Branches["main"]
	prevHead := cur.HeadCommitID
	prevRev := cur.Revision
	prevBucket := cur.BucketSize
	prevBlobBytes := cur.BlobBytes
	prevCiphertext := cur.Ciphertext
	prevUpdated := cur.UpdatedAt

	cur.Commits[commit.CommitID] = commit
	cur.Branches["main"] = commit.CommitID
	cur.HeadCommitID = commit.CommitID
	cur.Revision++
	cur.BucketSize = hdr.BucketSize
	cur.BlobBytes = len(commit.Ciphertext)
	cur.Ciphertext = commit.Ciphertext
	cur.UpdatedAt = now
	if err := s.persistVaultLocked(cur); err != nil {
		if !commitExisted {
			delete(cur.Commits, commit.CommitID)
			s.removePersistedVaultCommitLocked(id, commit.CommitID)
		}
		if hadMain {
			cur.Branches["main"] = prevMainHead
		} else {
			delete(cur.Branches, "main")
		}
		cur.HeadCommitID = prevHead
		cur.Revision = prevRev
		cur.BucketSize = prevBucket
		cur.BlobBytes = prevBlobBytes
		cur.Ciphertext = prevCiphertext
		cur.UpdatedAt = prevUpdated
		s.vaultsMu.Unlock()
		writeAPIError(w, http.StatusInternalServerError, "persist_failed", "failed to persist vault")
		return
	}
	out := BlindVaultRecord{
		VaultID:      cur.VaultID,
		Revision:     cur.Revision,
		HeadCommitID: cur.HeadCommitID,
		BucketSize:   cur.BucketSize,
		BlobBytes:    cur.BlobBytes,
		UpdatedAt:    cur.UpdatedAt,
	}
	s.vaultsMu.Unlock()

	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleDeleteVault(w http.ResponseWriter, r *http.Request, sess *Session) {
	if !sess.User.Role.CanMutate() {
		writeAPIError(w, http.StatusForbidden, "forbidden", fmt.Sprintf("role %q cannot delete vaults", sess.User.Role))
		return
	}

	id := r.PathValue("id")
	if !isValidVaultID(id) {
		writeAPIError(w, http.StatusBadRequest, "invalid_vault_id", "invalid vault id format")
		return
	}

	s.vaultsMu.Lock()
	cur, ok := s.vaults[id]
	if !ok || !cur.canAccess(sess.User.ID) {
		s.vaultsMu.Unlock()
		writeAPIError(w, http.StatusNotFound, "not_found", fmt.Sprintf("vault %q not found", id))
		return
	}
	if cur.OwnerID != sess.User.ID {
		s.vaultsMu.Unlock()
		writeAPIError(w, http.StatusForbidden, "forbidden", "only the vault owner may delete a vault")
		return
	}
	if err := s.removePersistedVaultLocked(id); err != nil {
		s.vaultsMu.Unlock()
		writeAPIError(w, http.StatusInternalServerError, "delete_failed", "failed to remove vault files")
		return
	}
	delete(s.vaults, id)
	s.vaultsMu.Unlock()

	w.WriteHeader(http.StatusNoContent)
}

func decodeVaultJSON(r *http.Request, dst any) error {
	defer r.Body.Close()
	dec := json.NewDecoder(io.LimitReader(r.Body, maxVaultBodyBytes))
	if err := dec.Decode(dst); err != nil {
		return fmt.Errorf("decode json: %w", err)
	}
	return nil
}
