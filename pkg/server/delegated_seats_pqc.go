package server

import (
	"crypto/ed25519"
	"crypto/mldsa"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"strings"
	"time"

	"github.com/NullPunktsystems/Gongjang-core/pkg/crypto/pqc"
)

const (
	delegatedOrgCertPQContext   = "nullpunkt.delegated_org_cert.v2"
	delegatedSeatLeasePQContext = "nullpunkt.delegated_seat_lease.v2"
)

// IssueDelegatedOrgCertHybrid signs a Tier-2 Master Org Certificate with BOTH
// Nullpunkt's root Ed25519 key and FIPS 204 ML-DSA-65 key, binding both the
// org's Ed25519 and ML-DSA-65 intermediate public keys.
func IssueDelegatedOrgCertHybrid(
	rootEdPriv ed25519.PrivateKey,
	rootPQPriv *mldsa.PrivateKey,
	rootKID, certID, orgID, orgName string,
	orgEdPub ed25519.PublicKey,
	orgPQPub *mldsa.PublicKey,
	maxSeats int,
	notBefore, expiresAt time.Time,
) (DelegatedOrgCert, error) {
	if len(rootEdPriv) != ed25519.PrivateKeySize {
		return DelegatedOrgCert{}, errors.New("delegated_seats: invalid root Ed25519 private key")
	}
	if rootPQPriv == nil {
		return DelegatedOrgCert{}, errors.New("delegated_seats: invalid root ML-DSA-65 private key")
	}
	if len(orgEdPub) != ed25519.PublicKeySize {
		return DelegatedOrgCert{}, errors.New("delegated_seats: invalid intermediate org Ed25519 public key")
	}
	if orgPQPub == nil {
		return DelegatedOrgCert{}, errors.New("delegated_seats: invalid intermediate org ML-DSA-65 public key")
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
		rootKID = "np-root-2026-v2-pq"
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
		OrgPubKeyB64: base64.StdEncoding.EncodeToString(orgEdPub),
		OrgPQPubB64:  base64.StdEncoding.EncodeToString(orgPQPub.Bytes()),
		PQAlg:        pqc.AlgHybridSig,
		MaxSeats:     maxSeats,
		NotBefore:    notBefore.UTC().Format(time.RFC3339),
		ExpiresAt:    expiresAt.UTC().Format(time.RFC3339),
	}
	msg := canonicalDelegatedOrgCertBytes(claims)
	edSig := ed25519.Sign(rootEdPriv, msg)
	pqSig, err := rootPQPriv.Sign(rand.Reader, msg, &mldsa.Options{Context: delegatedOrgCertPQContext})
	if err != nil {
		return DelegatedOrgCert{}, err
	}
	return DelegatedOrgCert{
		Claims:             claims,
		RootSignatureB64:   base64.StdEncoding.EncodeToString(edSig),
		RootPQSignatureB64: base64.StdEncoding.EncodeToString(pqSig),
	}, nil
}

// VerifyDelegatedOrgCertHybrid validates Tier-1 -> Tier-2 Master Org Certificate.
// When rootPQPub != nil OR PQ fields are present on cert, BOTH Ed25519 and ML-DSA-65
// signatures MUST verify (fail-closed on stripped/missing/corrupted PQ sig).
// When rootPQPub == nil and cert has no PQ fields, legacy v1 Ed25519 certs pass.
func VerifyDelegatedOrgCertHybrid(
	cert DelegatedOrgCert,
	rootEdPub ed25519.PublicKey,
	rootPQPub *mldsa.PublicKey,
	now time.Time,
) (ed25519.PublicKey, *mldsa.PublicKey, time.Time, time.Time, error) {
	orgEdPub, nbf, exp, err := VerifyDelegatedOrgCert(cert, rootEdPub, now)
	if err != nil {
		return nil, nil, time.Time{}, time.Time{}, err
	}

	pqPresent := strings.TrimSpace(cert.RootPQSignatureB64) != "" ||
		strings.TrimSpace(cert.Claims.OrgPQPubB64) != "" ||
		strings.TrimSpace(cert.Claims.PQAlg) != ""
	if rootPQPub == nil && !pqPresent {
		return orgEdPub, nil, nbf, exp, nil
	}
	if rootPQPub == nil {
		return nil, nil, time.Time{}, time.Time{}, ErrInvalidOrgCertSignature
	}
	if cert.Claims.PQAlg != pqc.AlgHybridSig {
		return nil, nil, time.Time{}, time.Time{}, ErrInvalidOrgCertSignature
	}
	if strings.TrimSpace(cert.RootPQSignatureB64) == "" {
		return nil, nil, time.Time{}, time.Time{}, ErrInvalidOrgCertSignature
	}
	rootPQSig, err := base64.StdEncoding.DecodeString(strings.TrimSpace(cert.RootPQSignatureB64))
	if err != nil || len(rootPQSig) != pqc.MLDSA65SignatureSize {
		return nil, nil, time.Time{}, time.Time{}, ErrInvalidOrgCertSignature
	}
	if err := mldsa.Verify(rootPQPub, canonicalDelegatedOrgCertBytes(cert.Claims), rootPQSig, &mldsa.Options{Context: delegatedOrgCertPQContext}); err != nil {
		return nil, nil, time.Time{}, time.Time{}, ErrInvalidOrgCertSignature
	}
	orgPQPubBytes, err := base64.StdEncoding.DecodeString(strings.TrimSpace(cert.Claims.OrgPQPubB64))
	if err != nil {
		return nil, nil, time.Time{}, time.Time{}, ErrInvalidOrgCertSignature
	}
	orgPQPub, err := pqc.ParseMLDSA65PublicKey(orgPQPubBytes)
	if err != nil {
		return nil, nil, time.Time{}, time.Time{}, ErrInvalidOrgCertSignature
	}
	return orgEdPub, orgPQPub, nbf, exp, nil
}

// SignDelegatedSeatLeaseHybrid signs a Tier-3 <=24h seat lease with BOTH Ed25519
// and ML-DSA-65 intermediate org keys.
func SignDelegatedSeatLeaseHybrid(
	orgEdPriv ed25519.PrivateKey,
	orgPQPriv *mldsa.PrivateKey,
	cert DelegatedOrgCert,
	leaseID, seatID string,
	seatIndex int,
	issuedAt, expiresAt time.Time,
) (DelegatedSeatLease, error) {
	if orgPQPriv == nil {
		return DelegatedSeatLease{}, errors.New("delegated_seats: invalid intermediate org ML-DSA-65 private key")
	}
	expectedPQPub, err := base64.StdEncoding.DecodeString(strings.TrimSpace(cert.Claims.OrgPQPubB64))
	if err != nil || len(expectedPQPub) != pqc.MLDSA65PublicKeySize {
		return DelegatedSeatLease{}, errors.New("delegated_seats: invalid org_pq_pub_key_b64 in certificate")
	}
	if subtle.ConstantTimeCompare(expectedPQPub, orgPQPriv.PublicKey().Bytes()) != 1 {
		return DelegatedSeatLease{}, ErrInvalidLeaseSignature
	}

	lease, err := SignDelegatedSeatLease(orgEdPriv, cert, leaseID, seatID, seatIndex, issuedAt, expiresAt)
	if err != nil {
		return DelegatedSeatLease{}, err
	}
	pqSig, err := orgPQPriv.Sign(rand.Reader, canonicalDelegatedSeatLeaseBytes(lease.Claims), &mldsa.Options{Context: delegatedSeatLeasePQContext})
	if err != nil {
		return DelegatedSeatLease{}, err
	}
	lease.OrgPQSignatureB64 = base64.StdEncoding.EncodeToString(pqSig)
	return lease, nil
}

// VerifyDelegatedSeatChainHybrid offline-verifies the full 3-tier chain with
// dual Ed25519 + ML-DSA-65 enforcement whenever rootPQPub != nil or PQ fields exist.
func VerifyDelegatedSeatChainHybrid(
	bundle DelegatedSeatBundle,
	rootEdPub ed25519.PublicKey,
	rootPQPub *mldsa.PublicKey,
	now time.Time,
) error {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	_, orgPQPub, _, _, err := VerifyDelegatedOrgCertHybrid(bundle.OrgCert, rootEdPub, rootPQPub, now)
	if err != nil {
		return err
	}
	if err := VerifyDelegatedSeatChain(bundle, rootEdPub, now); err != nil {
		return err
	}
	pqPresent := strings.TrimSpace(bundle.Lease.OrgPQSignatureB64) != ""
	if orgPQPub == nil && !pqPresent {
		return nil
	}
	if orgPQPub == nil || strings.TrimSpace(bundle.Lease.OrgPQSignatureB64) == "" {
		return ErrInvalidLeaseSignature
	}
	pqSig, err := base64.StdEncoding.DecodeString(strings.TrimSpace(bundle.Lease.OrgPQSignatureB64))
	if err != nil || len(pqSig) != pqc.MLDSA65SignatureSize {
		return ErrInvalidLeaseSignature
	}
	if err := mldsa.Verify(orgPQPub, canonicalDelegatedSeatLeaseBytes(bundle.Lease.Claims), pqSig, &mldsa.Options{Context: delegatedSeatLeasePQContext}); err != nil {
		return ErrInvalidLeaseSignature
	}
	return nil
}
