package main

import (
	"context"
	"crypto/ed25519"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/NullPunktsystems/Gongjang-core/pkg/server"
)

// OrgDelegatedCertRecord summarizes a stored Tier-2 Master Org Certificate in SQLite.
type OrgDelegatedCertRecord struct {
	CertID       string                  `json:"cert_id"`
	OrgID        string                  `json:"org_id"`
	OrgPubKeyB64 string                  `json:"org_pub_key_b64"`
	MaxSeats     int                     `json:"max_seats"`
	NotBefore    string                  `json:"not_before"`
	ExpiresAt    string                  `json:"expires_at"`
	RevokedAt    string                  `json:"revoked_at,omitempty"`
	CreatedBy    string                  `json:"created_by"`
	CreatedAt    string                  `json:"created_at"`
	Certificate  server.DelegatedOrgCert `json:"certificate"`
}

func (s *Store) InsertOrgDelegatedCert(ctx context.Context, cert server.DelegatedOrgCert, createdBy string, now time.Time) error {
	rawCert, err := json.Marshal(cert)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `
		INSERT INTO org_delegated_certs (cert_id, org_id, org_pub_key_b64, max_seats, not_before, expires_at, cert_json, revoked_at, created_by, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, NULL, ?, ?)`,
		cert.Claims.CertID,
		cert.Claims.OrgID,
		cert.Claims.OrgPubKeyB64,
		cert.Claims.MaxSeats,
		cert.Claims.NotBefore,
		cert.Claims.ExpiresAt,
		string(rawCert),
		createdBy,
		now.UTC().Format(time.RFC3339),
	)
	return err
}

func (s *Store) ListOrgDelegatedCerts(ctx context.Context, orgID string) ([]OrgDelegatedCertRecord, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT cert_id, org_id, org_pub_key_b64, max_seats, not_before, expires_at, cert_json, COALESCE(revoked_at,''), created_by, created_at
		FROM org_delegated_certs WHERE org_id = ? ORDER BY created_at DESC`, orgID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []OrgDelegatedCertRecord{}
	for rows.Next() {
		var rec OrgDelegatedCertRecord
		var certJSON string
		if err := rows.Scan(&rec.CertID, &rec.OrgID, &rec.OrgPubKeyB64, &rec.MaxSeats, &rec.NotBefore, &rec.ExpiresAt, &certJSON, &rec.RevokedAt, &rec.CreatedBy, &rec.CreatedAt); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(certJSON), &rec.Certificate)
		out = append(out, rec)
	}
	return out, rows.Err()
}

func (s *Store) IsDelegatedCertRevoked(ctx context.Context, certID string) bool {
	var revoked sql.NullString
	err := s.db.QueryRowContext(ctx, `SELECT revoked_at FROM org_delegated_certs WHERE cert_id = ?`, strings.TrimSpace(certID)).Scan(&revoked)
	if err != nil {
		return false
	}
	return revoked.Valid && strings.TrimSpace(revoked.String) != ""
}

func (s *Server) handleListOrgDelegatedCerts(w http.ResponseWriter, r *http.Request) {
	_, org, ok := s.requireOrgAdmin(w, r)
	if !ok {
		return
	}
	certs, err := s.store.ListOrgDelegatedCerts(r.Context(), org.ID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal_error"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"certificates": certs})
}

func (s *Server) handleIssueOrgDelegatedCert(w http.ResponseWriter, r *http.Request) {
	if !s.checkCSRF(w, r) {
		return
	}
	adminUser, org, ok := s.requireOrgAdmin(w, r)
	if !ok {
		return
	}
	if org.Status != "active" {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "organization_inactive"})
		return
	}

	var req struct {
		OrgPubKeyB64 string `json:"org_pub_key_b64"`
		MaxSeats     int    `json:"max_seats,omitempty"`
		TTLDays      int    `json:"ttl_days,omitempty"`
	}
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_json"})
		return
	}
	orgPubBytes, err := base64.StdEncoding.DecodeString(strings.TrimSpace(req.OrgPubKeyB64))
	if err != nil || len(orgPubBytes) != ed25519.PublicKeySize {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_org_pub_key_b64"})
		return
	}
	maxSeats := req.MaxSeats
	if maxSeats == 0 {
		maxSeats = org.SeatLimit
	}
	if maxSeats < 1 || maxSeats > org.SeatLimit {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "max_seats_exceeds_org_limit"})
		return
	}

	now := s.now().UTC()
	ttlDays := req.TTLDays
	if ttlDays <= 0 {
		ttlDays = 365
	}
	expiresAt := now.Add(time.Duration(ttlDays) * 24 * time.Hour)
	if orgValidUntil, pErr := time.Parse(time.RFC3339, org.ValidUntil); pErr == nil && orgValidUntil.Before(expiresAt) {
		expiresAt = orgValidUntil
	}
	if !expiresAt.After(now) {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "organization_subscription_expired"})
		return
	}

	certID, err := generatePrefixedID("dcert_", 10)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal_error"})
		return
	}
	cert, err := server.IssueDelegatedOrgCert(
		s.cfg.SigningKey,
		s.cfg.SigningKID,
		certID,
		org.ID,
		org.Name,
		ed25519.PublicKey(orgPubBytes),
		maxSeats,
		now,
		expiresAt,
	)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if err := s.store.InsertOrgDelegatedCert(r.Context(), cert, adminUser.ID, now); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal_error"})
		return
	}
	s.recordOrgAdminAudit(r.Context(), adminUser, org.ID, "delegated_cert.issue", certID, map[string]string{
		"max_seats":  strconv.Itoa(maxSeats),
		"expires_at": cert.Claims.ExpiresAt,
	})
	writeJSON(w, http.StatusCreated, cert)
}

func (s *Server) handleVerifyDelegatedSeatBundle(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Bundle server.DelegatedSeatBundle `json:"bundle"`
	}
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_json"})
		return
	}
	if s.store.IsDelegatedCertRevoked(r.Context(), req.Bundle.OrgCert.Claims.CertID) {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{
			"valid": false,
			"error": "delegated_org_cert_revoked",
		})
		return
	}
	rootPub := s.cfg.SigningKey.Public().(ed25519.PublicKey)
	if err := server.VerifyDelegatedSeatChain(req.Bundle, rootPub, s.now().UTC()); err != nil {
		errCode := "invalid_delegated_chain"
		switch {
		case errors.Is(err, server.ErrExpiredOrgCert):
			errCode = "expired_org_cert"
		case errors.Is(err, server.ErrExpiredSeatLease):
			errCode = "expired_seat_lease"
		case errors.Is(err, server.ErrDelegatedLeaseTTLTooLong):
			errCode = "lease_ttl_exceeds_24h"
		case errors.Is(err, server.ErrDelegatedSeatCapExceeded):
			errCode = "seat_cap_exceeded"
		case errors.Is(err, server.ErrInvalidOrgCertSignature):
			errCode = "invalid_org_cert_signature"
		case errors.Is(err, server.ErrInvalidLeaseSignature):
			errCode = "invalid_lease_signature"
		}
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{
			"valid": false,
			"error": errCode,
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"valid":      true,
		"org_id":     req.Bundle.OrgCert.Claims.OrgID,
		"cert_id":    req.Bundle.OrgCert.Claims.CertID,
		"seat_id":    req.Bundle.Lease.Claims.SeatID,
		"seat_index": req.Bundle.Lease.Claims.SeatIndex,
		"max_seats":  req.Bundle.OrgCert.Claims.MaxSeats,
		"expires_at": req.Bundle.Lease.Claims.ExpiresAt,
	})
}
