package server

import (
	"crypto/ed25519"
	"crypto/mldsa"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/NullPunktsystems/Gongjang-core/pkg/crypto/pqc"
)

const (
	// DelegatedOrgCertSchema and DelegatedSeatLeaseSchema identify the 3-tier
	// air-gapped Delegated-Ed25519 offline seat chain envelopes.
	DelegatedOrgCertSchema   = "nullpunkt.delegated_org_cert.v1"
	DelegatedSeatLeaseSchema = "nullpunkt.delegated_seat_lease.v1"

	// MaxDelegatedLeaseTTL caps air-gapped offline seat leases to 24 hours.
	MaxDelegatedLeaseTTL = 24 * time.Hour

	delegatedSkewTolerance = 5 * time.Minute
)

var (
	ErrInvalidOrgCertSignature   = errors.New("delegated_seats: invalid root Ed25519 signature on Master Org Certificate")
	ErrExpiredOrgCert            = errors.New("delegated_seats: Master Org Certificate is expired or not yet valid")
	ErrInvalidLeaseSignature     = errors.New("delegated_seats: invalid intermediate org Ed25519 signature on seat lease")
	ErrExpiredSeatLease          = errors.New("delegated_seats: seat lease is expired or not yet valid")
	ErrDelegatedLeaseTTLTooLong  = errors.New("delegated_seats: seat lease duration exceeds 24h maximum")
	ErrLeaseExceedsOrgCertBounds = errors.New("delegated_seats: seat lease timestamps fall outside Master Org Certificate validity")
	ErrDelegatedSeatCapExceeded  = errors.New("delegated_seats: seat index or concurrent active leases exceed licensed max_seats")
)

// DelegatedOrgCertClaims holds Tier-2 Master Org Certificate claims signed by Nullpunkt's root key.
type DelegatedOrgCertClaims struct {
	Schema        string `json:"schema"`
	CertID        string `json:"cert_id"`
	RootKID       string `json:"root_kid"`
	OrgID         string `json:"org_id"`
	OrgName       string `json:"org_name,omitempty"`
	OrgPubKeyB64  string `json:"org_pub_key_b64"`
	OrgPQPubB64   string `json:"org_pq_pub_key_b64,omitempty"`
	PQAlg         string `json:"pq_alg,omitempty"`
	MaxSeats      int    `json:"max_seats"`
	NotBefore     string `json:"not_before"`
	ExpiresAt     string `json:"expires_at"`
}

// DelegatedOrgCert pairs Tier-2 org certificate claims with the Nullpunkt root Ed25519
// (and optional FIPS 204 ML-DSA-65) signature.
type DelegatedOrgCert struct {
	Claims             DelegatedOrgCertClaims `json:"claims"`
	RootSignatureB64   string                 `json:"root_signature_b64"`
	RootPQSignatureB64 string                 `json:"root_pq_signature_b64,omitempty"`
}

// DelegatedSeatLeaseClaims holds Tier-3 short-lived (<=24h) seat lease claims signed by org_priv.
type DelegatedSeatLeaseClaims struct {
	Schema    string `json:"schema"`
	LeaseID   string `json:"lease_id"`
	CertID    string `json:"cert_id"`
	OrgID     string `json:"org_id"`
	SeatID    string `json:"seat_id"`
	SeatIndex int    `json:"seat_index"`
	IssuedAt  string `json:"issued_at"`
	ExpiresAt string `json:"expires_at"`
}

// DelegatedSeatLease pairs Tier-3 seat lease claims with the intermediate org_priv Ed25519
// (and optional FIPS 204 ML-DSA-65) signature.
type DelegatedSeatLease struct {
	Claims            DelegatedSeatLeaseClaims `json:"claims"`
	OrgSignatureB64   string                   `json:"org_signature_b64"`
	OrgPQSignatureB64 string                   `json:"org_pq_signature_b64,omitempty"`
}

// DelegatedSeatBundle packages a Tier-2 Master Org Certificate and Tier-3 24h Seat Lease
// for offline air-gapped verification against the Nullpunkt Root Public Key.
type DelegatedSeatBundle struct {
	OrgCert DelegatedOrgCert   `json:"org_cert"`
	Lease   DelegatedSeatLease `json:"lease"`
}

func canonicalDelegatedOrgCertBytes(c DelegatedOrgCertClaims) []byte {
	s := DelegatedOrgCertSchema + "\n" +
		c.CertID + "\n" +
		c.RootKID + "\n" +
		c.OrgID + "\n" +
		c.OrgName + "\n" +
		c.OrgPubKeyB64 + "\n" +
		strconv.Itoa(c.MaxSeats) + "\n" +
		c.NotBefore + "\n" +
		c.ExpiresAt + "\n"
	if c.OrgPQPubB64 != "" || c.PQAlg != "" {
		s += c.OrgPQPubB64 + "\n" + c.PQAlg + "\n"
	}
	return []byte(s)
}

func canonicalDelegatedSeatLeaseBytes(c DelegatedSeatLeaseClaims) []byte {
	s := DelegatedSeatLeaseSchema + "\n" +
		c.LeaseID + "\n" +
		c.CertID + "\n" +
		c.OrgID + "\n" +
		c.SeatID + "\n" +
		strconv.Itoa(c.SeatIndex) + "\n" +
		c.IssuedAt + "\n" +
		c.ExpiresAt + "\n"
	return []byte(s)
}

// IssueDelegatedOrgCert signs a Tier-2 Master Org Certificate with Nullpunkt's rootPriv key.
func IssueDelegatedOrgCert(rootPriv ed25519.PrivateKey, rootKID, certID, orgID, orgName string, orgPub ed25519.PublicKey, maxSeats int, notBefore, expiresAt time.Time) (DelegatedOrgCert, error) {
	if len(rootPriv) != ed25519.PrivateKeySize {
		return DelegatedOrgCert{}, errors.New("delegated_seats: invalid root Ed25519 private key")
	}
	if len(orgPub) != ed25519.PublicKeySize {
		return DelegatedOrgCert{}, errors.New("delegated_seats: invalid intermediate org Ed25519 public key")
	}
	orgID = strings.TrimSpace(orgID)
	certID = strings.TrimSpace(certID)
	rootKID = strings.TrimSpace(rootKID)
	if orgID == "" {
		return DelegatedOrgCert{}, errors.New("delegated_seats: org_id is required")
	}
	if certID == "" {
		var err error
		certID, err = randomHexToken("dcert_", 8)
		if err != nil {
			return DelegatedOrgCert{}, err
		}
	}
	if rootKID == "" {
		rootKID = "np-root-2026-v1"
	}
	if maxSeats < 1 {
		return DelegatedOrgCert{}, errors.New("delegated_seats: max_seats must be >= 1")
	}
	if !expiresAt.After(notBefore) {
		return DelegatedOrgCert{}, errors.New("delegated_seats: expires_at must be after not_before")
	}

	claims := DelegatedOrgCertClaims{
		Schema:       DelegatedOrgCertSchema,
		CertID:       certID,
		RootKID:      rootKID,
		OrgID:        orgID,
		OrgName:      strings.TrimSpace(orgName),
		OrgPubKeyB64: base64.StdEncoding.EncodeToString(orgPub),
		MaxSeats:     maxSeats,
		NotBefore:    notBefore.UTC().Format(time.RFC3339),
		ExpiresAt:    expiresAt.UTC().Format(time.RFC3339),
	}
	sig := ed25519.Sign(rootPriv, canonicalDelegatedOrgCertBytes(claims))
	return DelegatedOrgCert{
		Claims:           claims,
		RootSignatureB64: base64.StdEncoding.EncodeToString(sig),
	}, nil
}

// VerifyDelegatedOrgCert validates Tier-1 -> Tier-2 signature and validity window against rootPub.
func VerifyDelegatedOrgCert(cert DelegatedOrgCert, rootPub ed25519.PublicKey, now time.Time) (ed25519.PublicKey, time.Time, time.Time, error) {
	if len(rootPub) != ed25519.PublicKeySize {
		return nil, time.Time{}, time.Time{}, errors.New("delegated_seats: invalid root Ed25519 public key")
	}
	c := cert.Claims
	if c.Schema != DelegatedOrgCertSchema || strings.TrimSpace(c.CertID) == "" || strings.TrimSpace(c.OrgID) == "" {
		return nil, time.Time{}, time.Time{}, errors.New("delegated_seats: malformed Master Org Certificate claims")
	}
	if c.MaxSeats < 1 {
		return nil, time.Time{}, time.Time{}, ErrDelegatedSeatCapExceeded
	}
	orgPubBytes, err := base64.StdEncoding.DecodeString(strings.TrimSpace(c.OrgPubKeyB64))
	if err != nil || len(orgPubBytes) != ed25519.PublicKeySize {
		return nil, time.Time{}, time.Time{}, ErrInvalidOrgCertSignature
	}
	rootSig, err := base64.StdEncoding.DecodeString(strings.TrimSpace(cert.RootSignatureB64))
	if err != nil || len(rootSig) != ed25519.SignatureSize {
		return nil, time.Time{}, time.Time{}, ErrInvalidOrgCertSignature
	}
	if !ed25519.Verify(rootPub, canonicalDelegatedOrgCertBytes(c), rootSig) {
		return nil, time.Time{}, time.Time{}, ErrInvalidOrgCertSignature
	}
	nbf, err := time.Parse(time.RFC3339, c.NotBefore)
	if err != nil {
		return nil, time.Time{}, time.Time{}, errors.New("delegated_seats: invalid org cert not_before")
	}
	exp, err := time.Parse(time.RFC3339, c.ExpiresAt)
	if err != nil || !exp.After(nbf) {
		return nil, time.Time{}, time.Time{}, errors.New("delegated_seats: invalid org cert expires_at")
	}
	if !now.IsZero() {
		if now.Before(nbf.Add(-delegatedSkewTolerance)) || now.After(exp) {
			return nil, time.Time{}, time.Time{}, ErrExpiredOrgCert
		}
	}
	return ed25519.PublicKey(orgPubBytes), nbf, exp, nil
}

// SignDelegatedSeatLease signs a Tier-3 <=24h seat lease with the organization's intermediate orgPriv key.
func SignDelegatedSeatLease(orgPriv ed25519.PrivateKey, cert DelegatedOrgCert, leaseID, seatID string, seatIndex int, issuedAt, expiresAt time.Time) (DelegatedSeatLease, error) {
	if len(orgPriv) != ed25519.PrivateKeySize {
		return DelegatedSeatLease{}, errors.New("delegated_seats: invalid intermediate org Ed25519 private key")
	}
	expectedPub, err := base64.StdEncoding.DecodeString(strings.TrimSpace(cert.Claims.OrgPubKeyB64))
	if err != nil || len(expectedPub) != ed25519.PublicKeySize {
		return DelegatedSeatLease{}, errors.New("delegated_seats: invalid org_pub_key_b64 in certificate")
	}
	actualPub, ok := orgPriv.Public().(ed25519.PublicKey)
	if !ok || subtle.ConstantTimeCompare(expectedPub, actualPub) != 1 {
		return DelegatedSeatLease{}, ErrInvalidLeaseSignature
	}
	seatID = strings.TrimSpace(seatID)
	if seatID == "" {
		return DelegatedSeatLease{}, errors.New("delegated_seats: seat_id is required")
	}
	if seatIndex < 1 || seatIndex > cert.Claims.MaxSeats {
		return DelegatedSeatLease{}, ErrDelegatedSeatCapExceeded
	}
	if !expiresAt.After(issuedAt) {
		return DelegatedSeatLease{}, errors.New("delegated_seats: lease expires_at must be after issued_at")
	}
	if expiresAt.Sub(issuedAt) > MaxDelegatedLeaseTTL {
		return DelegatedSeatLease{}, ErrDelegatedLeaseTTLTooLong
	}
	if strings.TrimSpace(leaseID) == "" {
		leaseID, err = randomHexToken("lease_", 8)
		if err != nil {
			return DelegatedSeatLease{}, err
		}
	}
	claims := DelegatedSeatLeaseClaims{
		Schema:    DelegatedSeatLeaseSchema,
		LeaseID:   strings.TrimSpace(leaseID),
		CertID:    cert.Claims.CertID,
		OrgID:     cert.Claims.OrgID,
		SeatID:    seatID,
		SeatIndex: seatIndex,
		IssuedAt:  issuedAt.UTC().Format(time.RFC3339),
		ExpiresAt: expiresAt.UTC().Format(time.RFC3339),
	}
	sig := ed25519.Sign(orgPriv, canonicalDelegatedSeatLeaseBytes(claims))
	return DelegatedSeatLease{
		Claims:          claims,
		OrgSignatureB64: base64.StdEncoding.EncodeToString(sig),
	}, nil
}

// VerifyDelegatedSeatChain offline-verifies the full 3-tier chain:
// Nullpunkt Root PubKey -> Master Org Certificate -> <=24h Seat Lease.
func VerifyDelegatedSeatChain(bundle DelegatedSeatBundle, rootPub ed25519.PublicKey, now time.Time) error {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	orgPub, certNBF, certExp, err := VerifyDelegatedOrgCert(bundle.OrgCert, rootPub, now)
	if err != nil {
		return err
	}

	lc := bundle.Lease.Claims
	if lc.Schema != DelegatedSeatLeaseSchema || strings.TrimSpace(lc.LeaseID) == "" || strings.TrimSpace(lc.SeatID) == "" {
		return errors.New("delegated_seats: malformed seat lease claims")
	}
	if lc.CertID != bundle.OrgCert.Claims.CertID || lc.OrgID != bundle.OrgCert.Claims.OrgID {
		return errors.New("delegated_seats: seat lease cert_id or org_id does not match Master Org Certificate")
	}
	if lc.SeatIndex < 1 || lc.SeatIndex > bundle.OrgCert.Claims.MaxSeats {
		return ErrDelegatedSeatCapExceeded
	}

	iat, err := time.Parse(time.RFC3339, lc.IssuedAt)
	if err != nil {
		return errors.New("delegated_seats: invalid lease issued_at")
	}
	exp, err := time.Parse(time.RFC3339, lc.ExpiresAt)
	if err != nil || !exp.After(iat) {
		return errors.New("delegated_seats: invalid lease expires_at")
	}
	if exp.Sub(iat) > MaxDelegatedLeaseTTL {
		return ErrDelegatedLeaseTTLTooLong
	}
	if iat.Before(certNBF) || exp.After(certExp) {
		return ErrLeaseExceedsOrgCertBounds
	}
	if now.Before(iat.Add(-delegatedSkewTolerance)) || now.After(exp) {
		return ErrExpiredSeatLease
	}

	orgSig, err := base64.StdEncoding.DecodeString(strings.TrimSpace(bundle.Lease.OrgSignatureB64))
	if err != nil || len(orgSig) != ed25519.SignatureSize {
		return ErrInvalidLeaseSignature
	}
	if !ed25519.Verify(orgPub, canonicalDelegatedSeatLeaseBytes(lc), orgSig) {
		return ErrInvalidLeaseSignature
	}
	pqPresent := strings.TrimSpace(bundle.OrgCert.Claims.OrgPQPubB64) != "" ||
		strings.TrimSpace(bundle.OrgCert.Claims.PQAlg) != "" ||
		strings.TrimSpace(bundle.Lease.OrgPQSignatureB64) != ""
	if pqPresent {
		if bundle.OrgCert.Claims.PQAlg != pqc.AlgHybridSig {
			return ErrInvalidOrgCertSignature
		}
		orgPQPubBytes, err := base64.StdEncoding.DecodeString(strings.TrimSpace(bundle.OrgCert.Claims.OrgPQPubB64))
		if err != nil {
			return ErrInvalidOrgCertSignature
		}
		orgPQPub, err := pqc.ParseMLDSA65PublicKey(orgPQPubBytes)
		if err != nil {
			return ErrInvalidOrgCertSignature
		}
		pqSig, err := base64.StdEncoding.DecodeString(strings.TrimSpace(bundle.Lease.OrgPQSignatureB64))
		if err != nil || len(pqSig) != pqc.MLDSA65SignatureSize {
			return ErrInvalidLeaseSignature
		}
		if err := mldsa.Verify(orgPQPub, canonicalDelegatedSeatLeaseBytes(lc), pqSig, &mldsa.Options{Context: delegatedSeatLeasePQContext}); err != nil {
			return ErrInvalidLeaseSignature
		}
	}
	return nil
}

type activeDelegatedLease struct {
	seatIndex int
	expiresAt time.Time
	lease     DelegatedSeatLease
}

// DelegatedSeatAllocator issues and tracks concurrent <=24h air-gapped seat leases
// up to OrgCert.Claims.MaxSeats on a self-hosted Collaboration Server.
type DelegatedSeatAllocator struct {
	mu      sync.Mutex
	orgCert DelegatedOrgCert
	orgPriv ed25519.PrivateKey
	rootPub ed25519.PublicKey
	nowFn   func() time.Time
	active  map[string]*activeDelegatedLease
}

// NewDelegatedSeatAllocator validates cert + orgPriv against rootPub and initializes the concurrent seat allocator.
func NewDelegatedSeatAllocator(cert DelegatedOrgCert, orgPriv ed25519.PrivateKey, rootPub ed25519.PublicKey, nowFn func() time.Time) (*DelegatedSeatAllocator, error) {
	if nowFn == nil {
		nowFn = func() time.Time { return time.Now().UTC() }
	}
	orgPub, _, _, err := VerifyDelegatedOrgCert(cert, rootPub, time.Time{})
	if err != nil {
		return nil, err
	}
	if len(orgPriv) != ed25519.PrivateKeySize {
		return nil, errors.New("delegated_seats: invalid intermediate org private key")
	}
	actualPub, ok := orgPriv.Public().(ed25519.PublicKey)
	if !ok || subtle.ConstantTimeCompare(orgPub, actualPub) != 1 {
		return nil, ErrInvalidLeaseSignature
	}
	cpPriv := make(ed25519.PrivateKey, ed25519.PrivateKeySize)
	copy(cpPriv, orgPriv)
	cpRoot := make(ed25519.PublicKey, ed25519.PublicKeySize)
	copy(cpRoot, rootPub)
	return &DelegatedSeatAllocator{
		orgCert: cert,
		orgPriv: cpPriv,
		rootPub: cpRoot,
		nowFn:   nowFn,
		active:  make(map[string]*activeDelegatedLease),
	}, nil
}

func (a *DelegatedSeatAllocator) pruneLocked(now time.Time) {
	for seatID, entry := range a.active {
		if now.After(entry.expiresAt) {
			delete(a.active, seatID)
		}
	}
}

// AcquireLease issues or renews a <=24h signed DelegatedSeatBundle for seatID,
// strictly rejecting seat N+1 when all MaxSeats concurrent slots are occupied.
func (a *DelegatedSeatAllocator) AcquireLease(seatID string, requestedTTL time.Duration) (DelegatedSeatBundle, error) {
	seatID = strings.TrimSpace(seatID)
	if seatID == "" {
		return DelegatedSeatBundle{}, errors.New("delegated_seats: seat_id is required")
	}
	if requestedTTL <= 0 {
		requestedTTL = MaxDelegatedLeaseTTL
	}
	if requestedTTL > MaxDelegatedLeaseTTL {
		return DelegatedSeatBundle{}, ErrDelegatedLeaseTTLTooLong
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	now := a.nowFn().UTC().Truncate(time.Second)
	_, certNBF, certExp, err := VerifyDelegatedOrgCert(a.orgCert, a.rootPub, now)
	if err != nil {
		return DelegatedSeatBundle{}, err
	}
	if now.Before(certNBF) {
		now = certNBF
	}

	a.pruneLocked(now)

	var slot int
	if existing, ok := a.active[seatID]; ok {
		slot = existing.seatIndex
	} else {
		if len(a.active) >= a.orgCert.Claims.MaxSeats {
			return DelegatedSeatBundle{}, ErrDelegatedSeatCapExceeded
		}
		usedSlots := make(map[int]bool, len(a.active))
		for _, entry := range a.active {
			usedSlots[entry.seatIndex] = true
		}
		for idx := 1; idx <= a.orgCert.Claims.MaxSeats; idx++ {
			if !usedSlots[idx] {
				slot = idx
				break
			}
		}
	}

	exp := now.Add(requestedTTL)
	if exp.After(certExp) {
		exp = certExp
	}
	if !exp.After(now) {
		return DelegatedSeatBundle{}, ErrExpiredOrgCert
	}

	lease, err := SignDelegatedSeatLease(a.orgPriv, a.orgCert, "", seatID, slot, now, exp)
	if err != nil {
		return DelegatedSeatBundle{}, err
	}
	bundle := DelegatedSeatBundle{
		OrgCert: a.orgCert,
		Lease:   lease,
	}
	if err := VerifyDelegatedSeatChain(bundle, a.rootPub, now); err != nil {
		return DelegatedSeatBundle{}, err
	}
	a.active[seatID] = &activeDelegatedLease{
		seatIndex: slot,
		expiresAt: exp,
		lease:     lease,
	}
	return bundle, nil
}

// ReleaseLease frees seatID's concurrent slot immediately.
func (a *DelegatedSeatAllocator) ReleaseLease(seatID string) {
	a.mu.Lock()
	delete(a.active, strings.TrimSpace(seatID))
	a.mu.Unlock()
}

// ActiveCount returns the current number of unexpired delegated seat leases and MaxSeats.
func (a *DelegatedSeatAllocator) ActiveCount() (active int, maxSeats int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.pruneLocked(a.nowFn().UTC())
	return len(a.active), a.orgCert.Claims.MaxSeats
}

func (s *Server) handleAcquireDelegatedSeatLease(w http.ResponseWriter, r *http.Request, sess *Session) {
	if s.delegatedSeats == nil {
		writeAPIError(w, http.StatusServiceUnavailable, "delegated_seats_not_configured", "air-gapped Delegated-Ed25519 seat allocator is not configured on this server")
		return
	}
	var req struct {
		SeatID   string `json:"seat_id,omitempty"`
		TTLHours int    `json:"ttl_hours,omitempty"`
	}
	if r.Body != nil {
		if err := decodeJSONOptional(r, &req); err != nil {
			writeAPIError(w, http.StatusBadRequest, "bad_request", err.Error())
			return
		}
	}
	seatID := strings.TrimSpace(req.SeatID)
	if seatID == "" {
		seatID = seatIDForRequest(r, sess)
	}
	ttl := MaxDelegatedLeaseTTL
	if req.TTLHours > 0 {
		if req.TTLHours > int(MaxDelegatedLeaseTTL/time.Hour) {
			writeAPIError(w, http.StatusBadRequest, "lease_ttl_too_long", ErrDelegatedLeaseTTLTooLong.Error())
			return
		}
		ttl = time.Duration(req.TTLHours) * time.Hour
	}

	bundle, err := s.delegatedSeats.AcquireLease(seatID, ttl)
	if err != nil {
		if errors.Is(err, ErrDelegatedSeatCapExceeded) {
			active, maxS := s.delegatedSeats.ActiveCount()
			s.recordAudit(sess.User, "delegated_seat.acquire", "", seatID, "deny", map[string]string{"reason": "seat_cap_exceeded"})
			writeJSON(w, http.StatusForbidden, SeatLimitError{
				Error:       ErrCodeSeatLimitExceeded,
				MaxSeats:    maxS,
				ActiveSeats: active,
			})
			return
		}
		if errors.Is(err, ErrDelegatedLeaseTTLTooLong) {
			writeAPIError(w, http.StatusBadRequest, "lease_ttl_too_long", err.Error())
			return
		}
		writeAPIError(w, http.StatusForbidden, "delegated_lease_denied", err.Error())
		return
	}
	s.recordAudit(sess.User, "delegated_seat.acquire", "", seatID, "allow", map[string]string{
		"seat_index": strconv.Itoa(bundle.Lease.Claims.SeatIndex),
		"expires_at": bundle.Lease.Claims.ExpiresAt,
	})
	writeJSON(w, http.StatusCreated, bundle)
}

func (s *Server) handleReleaseDelegatedSeatLease(w http.ResponseWriter, r *http.Request, sess *Session) {
	if s.delegatedSeats == nil {
		writeAPIError(w, http.StatusServiceUnavailable, "delegated_seats_not_configured", "air-gapped Delegated-Ed25519 seat allocator is not configured")
		return
	}
	seatID := strings.TrimSpace(r.PathValue("seat_id"))
	if seatID != sess.User.ID && seatID != sess.User.Username && !sess.User.Role.CanApproveMain() {
		writeAPIError(w, http.StatusForbidden, "forbidden", "cannot release another user's seat lease without Lead-Reviewer or Admin role")
		return
	}
	s.delegatedSeats.ReleaseLease(seatID)
	s.recordAudit(sess.User, "delegated_seat.release", "", seatID, "allow", nil)
	writeJSON(w, http.StatusOK, map[string]any{"released": true, "seat_id": seatID})
}

func (s *Server) handleVerifyDelegatedSeatHTTP(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Bundle        DelegatedSeatBundle `json:"bundle"`
		RootPubKeyB64 string              `json:"root_pub_key_b64,omitempty"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeAPIError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	rootPub := s.cfg.DelegatedRootPubKey
	if strings.TrimSpace(req.RootPubKeyB64) != "" {
		dec, err := base64.StdEncoding.DecodeString(strings.TrimSpace(req.RootPubKeyB64))
		if err != nil || len(dec) != ed25519.PublicKeySize {
			writeAPIError(w, http.StatusBadRequest, "invalid_root_pubkey", "root_pub_key_b64 must be std base64 of 32-byte Ed25519 public key")
			return
		}
		rootPub = ed25519.PublicKey(dec)
	}
	if len(rootPub) != ed25519.PublicKeySize {
		writeAPIError(w, http.StatusServiceUnavailable, "root_key_unconfigured", "DelegatedRootPubKey is not configured")
		return
	}
	if err := VerifyDelegatedSeatChain(req.Bundle, rootPub, s.nowUTC()); err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{
			"valid": false,
			"error": err.Error(),
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"valid":      true,
		"org_id":     req.Bundle.OrgCert.Claims.OrgID,
		"seat_id":    req.Bundle.Lease.Claims.SeatID,
		"seat_index": req.Bundle.Lease.Claims.SeatIndex,
		"max_seats":  req.Bundle.OrgCert.Claims.MaxSeats,
		"expires_at": req.Bundle.Lease.Claims.ExpiresAt,
	})
}
