package server

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const (
	// DesignSignOffSchema is the frozen Wave 5 Contract B envelope schema.
	DesignSignOffSchema = "nullpunkt.design_signoff.v1"

	// DefaultSignOffStandard is the civilian ISO/aerospace QA standard label.
	DefaultSignOffStandard = "ISO-9001/AS9100"

	// SignOffAuthEd25519, SignOffAuthPasskeyEd25519, SignOffAuthHybrid, and
	// SignOffAuthPasskeyHybrid are the valid auth_method values.
	SignOffAuthEd25519        = "ed25519"
	SignOffAuthPasskeyEd25519 = "passkey-" + "ed25519"
	SignOffAuthHybrid         = "ed25519+ml-dsa-65"
	SignOffAuthPasskeyHybrid  = "passkey-ed25519+ml-dsa-65"

	maxSignOffArtifactBytes = 256 << 20
)

var (
	ErrSignOffInvalidSchema    = errors.New("signoff: invalid or unsupported schema")
	ErrSignOffDigestMismatch   = errors.New("signoff: STEP or TDP SHA-256 digest mismatch")
	ErrSignOffUntrustedSigner  = errors.New("signoff: signer public key does not match trusted key")
	ErrSignOffInvalidSignature = errors.New("signoff: Ed25519 signature verification failed")
)

// DesignSignOffEnvelope implements Wave 5 Contract B (#157) for cryptographic
// Passkey/Ed25519 (and hybrid Ed25519 + ML-DSA-65) design sign-off on frozen STEP + TDP bundles.
type DesignSignOffEnvelope struct {
	Schema         string `json:"schema"`
	ProjectID      string `json:"project_id"`
	Revision       string `json:"revision"`
	Standard       string `json:"standard"`
	StepSHA256     string `json:"step_sha256"`
	TDPSHA256      string `json:"tdp_sha256"`
	BundleSHA256   string `json:"bundle_sha256"`
	SignerID       string `json:"signer_id"`
	SignerRole     string `json:"signer_role"`
	AuthMethod     string `json:"auth_method"`
	PublicKeyB64   string `json:"public_key_b64"`
	PQPublicKeyB64 string `json:"pq_public_key_b64,omitempty"`
	SignedAt       string `json:"signed_at"`
	SignatureB64   string `json:"signature_b64"`
	PQSignatureB64 string `json:"pq_signature_b64,omitempty"`
}

// SignDesignBundleInput holds input parameters for SignDesignBundle.
type SignDesignBundleInput struct {
	ProjectID  string
	Revision   string
	Standard   string
	StepSHA256 string
	TDPSHA256  string
	SignerID   string
	SignerRole string
	AuthMethod string
	SignedAt   time.Time
}

func isLowerHex64(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := range len(s) {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func hasDotDotSegment(p string) bool {
	for _, seg := range strings.FieldsFunc(filepath.ToSlash(p), func(r rune) bool { return r == '/' }) {
		if seg == ".." {
			return true
		}
	}
	return false
}

// ComputeBundleSHA256 computes the canonical Contract B bundle_sha256 from
// 64-char lowercase hex step_sha256 and tdp_sha256 digests.
func ComputeBundleSHA256(stepSHA256, tdpSHA256 string) (string, error) {
	stepSHA256 = strings.ToLower(strings.TrimSpace(stepSHA256))
	tdpSHA256 = strings.ToLower(strings.TrimSpace(tdpSHA256))
	if !isLowerHex64(stepSHA256) {
		return "", errors.New("signoff: step_sha256 must be a 64-char lowercase hex SHA-256")
	}
	if !isLowerHex64(tdpSHA256) {
		return "", errors.New("signoff: tdp_sha256 must be a 64-char lowercase hex SHA-256")
	}
	preimage := "nullpunkt-design-signoff-v1\nstep:" + stepSHA256 + "\ntdp:" + tdpSHA256 + "\n"
	sum := sha256.Sum256([]byte(preimage))
	return hex.EncodeToString(sum[:]), nil
}

// ComputeBundleDigestsFromBytes computes step_sha256, tdp_sha256, and bundle_sha256 from in-memory bytes.
func ComputeBundleDigestsFromBytes(stepBytes, tdpBytes []byte) (stepSHA, tdpSHA, bundleSHA string) {
	sSum := sha256.Sum256(stepBytes)
	tSum := sha256.Sum256(tdpBytes)
	stepSHA = hex.EncodeToString(sSum[:])
	tdpSHA = hex.EncodeToString(tSum[:])
	bundleSHA, _ = ComputeBundleSHA256(stepSHA, tdpSHA)
	return stepSHA, tdpSHA, bundleSHA
}

// ComputeBundleDigests computes Contract B step_sha256, tdp_sha256, and bundle_sha256
// from a STEP file path and a TDP archive file or TDP directory path.
func ComputeBundleDigests(stepPath, tdpPath string) (stepSHA, tdpSHA, bundleSHA string, err error) {
	stepPath = strings.TrimSpace(stepPath)
	tdpPath = strings.TrimSpace(tdpPath)
	if stepPath == "" || tdpPath == "" {
		return "", "", "", errors.New("signoff: stepPath and tdpPath are required")
	}
	if hasDotDotSegment(stepPath) || hasDotDotSegment(tdpPath) {
		return "", "", "", errors.New("signoff: path traversal '..' is forbidden")
	}

	stepInfo, err := os.Lstat(stepPath)
	if err != nil {
		return "", "", "", fmt.Errorf("signoff: stat step file: %w", err)
	}
	if !stepInfo.Mode().IsRegular() {
		return "", "", "", errors.New("signoff: step path must be a regular file")
	}
	if stepInfo.Size() > maxSignOffArtifactBytes {
		return "", "", "", errors.New("signoff: step file exceeds size limit")
	}
	stepRaw, err := os.ReadFile(stepPath)
	if err != nil {
		return "", "", "", fmt.Errorf("signoff: read step file: %w", err)
	}
	sSum := sha256.Sum256(stepRaw)
	stepSHA = hex.EncodeToString(sSum[:])

	tdpInfo, err := os.Lstat(tdpPath)
	if err != nil {
		return "", "", "", fmt.Errorf("signoff: stat tdp path: %w", err)
	}
	if tdpInfo.Mode()&os.ModeSymlink != 0 {
		return "", "", "", errors.New("signoff: symlink tdp path is forbidden")
	}
	if tdpInfo.IsDir() {
		tdpSHA, err = computeTDPDirSHA256(tdpPath)
		if err != nil {
			return "", "", "", err
		}
	} else {
		if !tdpInfo.Mode().IsRegular() {
			return "", "", "", errors.New("signoff: tdp path must be a regular file or directory")
		}
		if tdpInfo.Size() > maxSignOffArtifactBytes {
			return "", "", "", errors.New("signoff: tdp archive exceeds size limit")
		}
		tdpRaw, err := os.ReadFile(tdpPath)
		if err != nil {
			return "", "", "", fmt.Errorf("signoff: read tdp file: %w", err)
		}
		tSum := sha256.Sum256(tdpRaw)
		tdpSHA = hex.EncodeToString(tSum[:])
	}

	bundleSHA, err = ComputeBundleSHA256(stepSHA, tdpSHA)
	if err != nil {
		return "", "", "", err
	}
	return stepSHA, tdpSHA, bundleSHA, nil
}

func computeTDPDirSHA256(root string) (string, error) {
	type item struct {
		rel string
		sha string
	}
	var items []item
	var total int64
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if path == root {
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			return errors.New("signoff: symlinks inside TDP directory are forbidden")
		}
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			return errors.New("signoff: non-regular file inside TDP directory")
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		total += info.Size()
		if total > maxSignOffArtifactBytes {
			return errors.New("signoff: TDP directory exceeds total size limit")
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		relSlash := filepath.ToSlash(rel)
		if relSlash == "" || strings.HasPrefix(relSlash, "../") || relSlash == ".." {
			return errors.New("signoff: invalid relative path in TDP directory")
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(raw)
		items = append(items, item{rel: relSlash, sha: hex.EncodeToString(sum[:])})
		return nil
	})
	if err != nil {
		return "", err
	}
	sort.Slice(items, func(i, j int) bool { return items[i].rel < items[j].rel })
	h := sha256.New()
	for _, it := range items {
		h.Write([]byte(it.rel))
		h.Write([]byte{0})
		h.Write([]byte(it.sha))
		h.Write([]byte{'\n'})
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func canonicalDesignSignOffBytes(env DesignSignOffEnvelope) []byte {
	s := DesignSignOffSchema + "\n" +
		env.ProjectID + "\n" +
		env.Revision + "\n" +
		env.StepSHA256 + "\n" +
		env.TDPSHA256 + "\n" +
		env.BundleSHA256 + "\n" +
		env.SignerID + "\n" +
		env.SignerRole + "\n" +
		env.SignedAt + "\n"
	if env.AuthMethod == SignOffAuthHybrid || env.AuthMethod == SignOffAuthPasskeyHybrid || strings.TrimSpace(env.PQPublicKeyB64) != "" {
		s += env.AuthMethod + "\n" + env.PQPublicKeyB64 + "\n"
	}
	return []byte(s)
}

// SignDesignBundle signs frozen STEP + TDP digests under Contract B (#157).
func SignDesignBundle(priv ed25519.PrivateKey, in SignDesignBundleInput) (DesignSignOffEnvelope, error) {
	if len(priv) != ed25519.PrivateKeySize {
		return DesignSignOffEnvelope{}, errors.New("signoff: invalid Ed25519 private key length")
	}
	projID := strings.TrimSpace(in.ProjectID)
	rev := strings.TrimSpace(in.Revision)
	signerID := strings.TrimSpace(in.SignerID)
	signerRole := strings.TrimSpace(in.SignerRole)
	if projID == "" || rev == "" || signerID == "" || signerRole == "" {
		return DesignSignOffEnvelope{}, errors.New("signoff: project_id, revision, signer_id, and signer_role are required")
	}
	bundleSHA, err := ComputeBundleSHA256(in.StepSHA256, in.TDPSHA256)
	if err != nil {
		return DesignSignOffEnvelope{}, err
	}
	standard := strings.TrimSpace(in.Standard)
	if standard == "" {
		standard = DefaultSignOffStandard
	}
	authMethod := strings.TrimSpace(in.AuthMethod)
	if authMethod == "" {
		authMethod = SignOffAuthEd25519
	}
	if authMethod != SignOffAuthEd25519 && authMethod != SignOffAuthPasskeyEd25519 {
		return DesignSignOffEnvelope{}, fmt.Errorf("signoff: unsupported auth_method %q", authMethod)
	}
	signedAt := in.SignedAt
	if signedAt.IsZero() {
		signedAt = time.Now().UTC()
	}
	pub := priv.Public().(ed25519.PublicKey)
	env := DesignSignOffEnvelope{
		Schema:       DesignSignOffSchema,
		ProjectID:    projID,
		Revision:     rev,
		Standard:     standard,
		StepSHA256:   strings.ToLower(strings.TrimSpace(in.StepSHA256)),
		TDPSHA256:    strings.ToLower(strings.TrimSpace(in.TDPSHA256)),
		BundleSHA256: bundleSHA,
		SignerID:     signerID,
		SignerRole:   signerRole,
		AuthMethod:   authMethod,
		PublicKeyB64: base64.StdEncoding.EncodeToString(pub),
		SignedAt:     signedAt.UTC().Format(time.RFC3339),
	}
	sig := ed25519.Sign(priv, canonicalDesignSignOffBytes(env))
	env.SignatureB64 = base64.StdEncoding.EncodeToString(sig)
	return env, nil
}

// VerifyDesignSignOff verifies Contract B schema, bundle SHA-256 derivation,
// optional expected STEP/TDP digests, optional trusted public key, and Ed25519
// (plus ML-DSA-65 when hybrid fields/auth_method are present) signature.
func VerifyDesignSignOff(env DesignSignOffEnvelope, expectedStepSHA, expectedTDPSHA string, trustedPub ed25519.PublicKey) error {
	return VerifyDesignSignOffHybrid(env, expectedStepSHA, expectedTDPSHA, trustedPub, nil)
}

func verifyDesignSignOffCore(env DesignSignOffEnvelope, expectedStepSHA, expectedTDPSHA string, trustedPub ed25519.PublicKey) error {
	if env.Schema != DesignSignOffSchema {
		return fmt.Errorf("%w: got %q", ErrSignOffInvalidSchema, env.Schema)
	}
	if strings.TrimSpace(env.ProjectID) == "" || strings.TrimSpace(env.Revision) == "" ||
		strings.TrimSpace(env.SignerID) == "" || strings.TrimSpace(env.SignerRole) == "" {
		return errors.New("signoff: missing required envelope metadata fields")
	}
	switch env.AuthMethod {
	case SignOffAuthEd25519, SignOffAuthPasskeyEd25519, SignOffAuthHybrid, SignOffAuthPasskeyHybrid:
	default:
		return fmt.Errorf("signoff: invalid auth_method %q", env.AuthMethod)
	}
	if _, err := time.Parse(time.RFC3339, env.SignedAt); err != nil {
		return fmt.Errorf("signoff: invalid signed_at RFC3339 timestamp: %w", err)
	}
	if !isLowerHex64(env.StepSHA256) || !isLowerHex64(env.TDPSHA256) || !isLowerHex64(env.BundleSHA256) {
		return fmt.Errorf("%w: malformed hex digest", ErrSignOffDigestMismatch)
	}
	wantBundle, err := ComputeBundleSHA256(env.StepSHA256, env.TDPSHA256)
	if err != nil {
		return err
	}
	if subtle.ConstantTimeCompare([]byte(env.BundleSHA256), []byte(wantBundle)) != 1 {
		return fmt.Errorf("%w: bundle_sha256 does not match step_sha256 + tdp_sha256", ErrSignOffDigestMismatch)
	}
	if expStep := strings.ToLower(strings.TrimSpace(expectedStepSHA)); expStep != "" {
		if subtle.ConstantTimeCompare([]byte(env.StepSHA256), []byte(expStep)) != 1 {
			return fmt.Errorf("%w: step_sha256 mismatch", ErrSignOffDigestMismatch)
		}
	}
	if expTDP := strings.ToLower(strings.TrimSpace(expectedTDPSHA)); expTDP != "" {
		if subtle.ConstantTimeCompare([]byte(env.TDPSHA256), []byte(expTDP)) != 1 {
			return fmt.Errorf("%w: tdp_sha256 mismatch", ErrSignOffDigestMismatch)
		}
	}

	pubBytes, err := base64.StdEncoding.DecodeString(strings.TrimSpace(env.PublicKeyB64))
	if err != nil || len(pubBytes) != ed25519.PublicKeySize {
		return fmt.Errorf("%w: invalid public_key_b64", ErrSignOffInvalidSignature)
	}
	if len(trustedPub) > 0 {
		if len(trustedPub) != ed25519.PublicKeySize || subtle.ConstantTimeCompare(pubBytes, trustedPub) != 1 {
			return ErrSignOffUntrustedSigner
		}
	}
	sigBytes, err := base64.StdEncoding.DecodeString(strings.TrimSpace(env.SignatureB64))
	if err != nil || len(sigBytes) != ed25519.SignatureSize {
		return fmt.Errorf("%w: invalid signature_b64", ErrSignOffInvalidSignature)
	}
	if !ed25519.Verify(ed25519.PublicKey(pubBytes), canonicalDesignSignOffBytes(env), sigBytes) {
		return ErrSignOffInvalidSignature
	}
	return nil
}

// VerifyDesignSignOffFiles recomputes STEP + TDP digests from disk and verifies env.
func VerifyDesignSignOffFiles(env DesignSignOffEnvelope, stepPath, tdpPath string, trustedPub ed25519.PublicKey) error {
	stepSHA, tdpSHA, _, err := ComputeBundleDigests(stepPath, tdpPath)
	if err != nil {
		return err
	}
	return VerifyDesignSignOff(env, stepSHA, tdpSHA, trustedPub)
}

// RegisterTrustedSignOffKey registers a trusted Ed25519 public key for signerID (or "*" wildcard).
func (s *Server) RegisterTrustedSignOffKey(signerID string, pub ed25519.PublicKey) error {
	signerID = strings.TrimSpace(signerID)
	if signerID == "" || len(pub) != ed25519.PublicKeySize {
		return errors.New("server: signerID and 32-byte Ed25519 public key are required")
	}
	cp := make(ed25519.PublicKey, ed25519.PublicKeySize)
	copy(cp, pub)
	s.signOffKeysMu.Lock()
	s.signOffKeys[signerID] = cp
	s.signOffKeysMu.Unlock()
	return nil
}

func (s *Server) lookupTrustedSignOffKey(signerID string) (ed25519.PublicKey, bool) {
	s.signOffKeysMu.RLock()
	defer s.signOffKeysMu.RUnlock()
	if len(s.signOffKeys) == 0 {
		return nil, false
	}
	if pub, ok := s.signOffKeys[strings.TrimSpace(signerID)]; ok {
		return pub, true
	}
	if pub, ok := s.signOffKeys["*"]; ok {
		return pub, true
	}
	return nil, true // registry non-empty, signer not trusted
}

func (s *Server) handleListProjectSignOffs(w http.ResponseWriter, r *http.Request, _ *Session) {
	id := r.PathValue("id")
	rm, ok := s.getRoom(id)
	if !ok {
		writeAPIError(w, http.StatusNotFound, "not_found", fmt.Sprintf("project %q not found", id))
		return
	}
	rm.mu.RLock()
	list := make([]DesignSignOffEnvelope, len(rm.signoffs))
	copy(list, rm.signoffs)
	rm.mu.RUnlock()
	writeJSON(w, http.StatusOK, map[string]any{"signoffs": list})
}

func (s *Server) handleRecordProjectSignOff(w http.ResponseWriter, r *http.Request, sess *Session) {
	if !sess.User.Role.CanApproveMain() {
		s.recordAudit(sess.User, "signoff.record", r.PathValue("id"), "", "deny", map[string]string{"reason": "lead_reviewer_required"})
		writeAPIError(w, http.StatusForbidden, "lead_reviewer_required", "recording an ISO 9001 / AS9100 design sign-off requires Lead-Reviewer or Admin role")
		return
	}
	id := r.PathValue("id")
	rm, ok := s.getRoom(id)
	if !ok {
		writeAPIError(w, http.StatusNotFound, "not_found", fmt.Sprintf("project %q not found", id))
		return
	}
	var env DesignSignOffEnvelope
	if err := decodeJSON(r, &env); err != nil {
		writeAPIError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	if env.ProjectID != rm.id {
		writeAPIError(w, http.StatusBadRequest, "project_mismatch", fmt.Sprintf("envelope project_id %q does not match %q", env.ProjectID, rm.id))
		return
	}
	trustedPub, enforceRegistry := s.lookupTrustedSignOffKey(env.SignerID)
	if enforceRegistry && len(trustedPub) == 0 {
		s.recordAudit(sess.User, "signoff.record", rm.id, env.Revision, "deny", map[string]string{"signer_id": env.SignerID, "reason": "untrusted_signer"})
		writeAPIError(w, http.StatusForbidden, "untrusted_signer", fmt.Sprintf("signer %q is not registered in trusted sign-off keyring", env.SignerID))
		return
	}
	if err := VerifyDesignSignOff(env, "", "", trustedPub); err != nil {
		s.recordAudit(sess.User, "signoff.record", rm.id, env.Revision, "deny", map[string]string{"error": err.Error()})
		writeAPIError(w, http.StatusUnprocessableEntity, "invalid_signoff", err.Error())
		return
	}

	rm.mu.Lock()
	rm.signoffs = append(rm.signoffs, env)
	rm.mu.Unlock()

	s.recordAudit(sess.User, "signoff.record", rm.id, env.Revision, "allow", map[string]string{
		"bundle_sha256": env.BundleSHA256,
		"signer_id":     env.SignerID,
		"standard":      env.Standard,
	})
	writeJSON(w, http.StatusCreated, env)
}

type verifySignOffHTTPRequest struct {
	Envelope       *DesignSignOffEnvelope `json:"envelope,omitempty"`
	ExpectedStep   string                 `json:"expected_step_sha256,omitempty"`
	ExpectedTDP    string                 `json:"expected_tdp_sha256,omitempty"`
	TrustedPubB64  string                 `json:"trusted_public_key_b64,omitempty"`
	DesignSignOffEnvelope
}

func (s *Server) handleVerifySignOffHTTP(w http.ResponseWriter, r *http.Request) {
	// If a Bearer token is supplied, enforce user session OR CI token with "signoff:verify".
	if extractBearerToken(r, false) != "" {
		if _, ok := s.authorizeUserOrCI(w, r, "signoff:verify", true); !ok {
			return
		}
	} else if s.cfg.RequireProtectedMain || len(s.ciAuth.pubKeysSnapshot()) > 0 {
		if _, ok := s.authorizeUserOrCI(w, r, "signoff:verify", true); !ok {
			return
		}
	}

	raw, err := readBoundedBody(r, 1<<20)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	var req verifySignOffHTTPRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		writeAPIError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	env := req.DesignSignOffEnvelope
	if req.Envelope != nil && req.Envelope.Schema != "" {
		env = *req.Envelope
	}

	var trustedPub ed25519.PublicKey
	if strings.TrimSpace(req.TrustedPubB64) != "" {
		dec, dErr := base64.StdEncoding.DecodeString(strings.TrimSpace(req.TrustedPubB64))
		if dErr != nil || len(dec) != ed25519.PublicKeySize {
			writeAPIError(w, http.StatusBadRequest, "invalid_trusted_pubkey", "trusted_public_key_b64 must be std base64 of 32-byte Ed25519 key")
			return
		}
		trustedPub = ed25519.PublicKey(dec)
	} else if regPub, enforce := s.lookupTrustedSignOffKey(env.SignerID); enforce {
		if len(regPub) == 0 {
			writeAPIError(w, http.StatusForbidden, "untrusted_signer", fmt.Sprintf("signer %q is not in trusted sign-off keyring", env.SignerID))
			return
		}
		trustedPub = regPub
	}

	if err := VerifyDesignSignOff(env, req.ExpectedStep, req.ExpectedTDP, trustedPub); err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{
			"valid": false,
			"error": err.Error(),
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"valid":         true,
		"schema":        env.Schema,
		"project_id":    env.ProjectID,
		"revision":      env.Revision,
		"bundle_sha256": env.BundleSHA256,
		"signer_id":     env.SignerID,
	})
}

func readBoundedBody(r *http.Request, limit int64) ([]byte, error) {
	defer r.Body.Close()
	var buf bytes.Buffer
	if _, err := buf.ReadFrom(io.LimitReader(r.Body, limit+1)); err != nil {
		return nil, fmt.Errorf("read body: %w", err)
	}
	if int64(buf.Len()) > limit {
		return nil, errors.New("request body exceeds maximum allowed size")
	}
	return buf.Bytes(), nil
}

// RecordDesignSignOff submits a verified Contract B sign-off envelope for projectID.
func (c *Client) RecordDesignSignOff(ctx context.Context, projectID string, env DesignSignOffEnvelope) (*DesignSignOffEnvelope, error) {
	var out DesignSignOffEnvelope
	if err := c.doJSON(ctx, http.MethodPost, "/api/v1/projects/"+url.PathEscape(projectID)+"/signoffs", env, &out, true); err != nil {
		return nil, err
	}
	return &out, nil
}

// ListDesignSignOffs lists recorded design sign-off envelopes for projectID.
func (c *Client) ListDesignSignOffs(ctx context.Context, projectID string) ([]DesignSignOffEnvelope, error) {
	var resp struct {
		SignOffs []DesignSignOffEnvelope `json:"signoffs"`
	}
	if err := c.doJSON(ctx, http.MethodGet, "/api/v1/projects/"+url.PathEscape(projectID)+"/signoffs", nil, &resp, true); err != nil {
		return nil, err
	}
	return resp.SignOffs, nil
}
