package server

import (
	"bytes"
	"crypto/ed25519"
	"crypto/mldsa"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestVerifyDelegatedSeatChainRejectsDowngradedOrCorruptPQLease(t *testing.T) {
	t.Parallel()

	rootEdPub, rootEdPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	rootPQPriv, err := mldsa.GenerateKey(mldsa.MLDSA65())
	if err != nil {
		t.Fatal(err)
	}
	orgEdPub, orgEdPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	orgPQPriv, err := mldsa.GenerateKey(mldsa.MLDSA65())
	if err != nil {
		t.Fatal(err)
	}

	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	cert, err := IssueDelegatedOrgCertHybrid(
		rootEdPriv, rootPQPriv, "np-root-2026-v2", "dcert_pq_1", "org_pq_1", "PQ Aero",
		orgEdPub, orgPQPriv.PublicKey(), 5, now.Add(-time.Hour), now.Add(30*24*time.Hour),
	)
	if err != nil {
		t.Fatalf("IssueDelegatedOrgCertHybrid: %v", err)
	}
	lease, err := SignDelegatedSeatLeaseHybrid(
		orgEdPriv, orgPQPriv, cert, "lease_pq_1", "seat_1", 1, now, now.Add(12*time.Hour),
	)
	if err != nil {
		t.Fatalf("SignDelegatedSeatLeaseHybrid: %v", err)
	}

	// Valid hybrid bundle must pass VerifyDelegatedSeatChain.
	validBundle := DelegatedSeatBundle{OrgCert: cert, Lease: lease}
	if err := VerifyDelegatedSeatChain(validBundle, rootEdPub, now); err != nil {
		t.Fatalf("valid hybrid bundle rejected: %v", err)
	}

	// PoV 1: Stripped OrgPQSignatureB64 on a hybrid org cert must FAIL CLOSED (no silent PQ downgrade).
	stripped := validBundle
	stripped.Lease.OrgPQSignatureB64 = ""
	if err := VerifyDelegatedSeatChain(stripped, rootEdPub, now); err == nil {
		t.Fatal("VULN-CORE-01: VerifyDelegatedSeatChain accepted hybrid bundle with stripped org_pq_signature_b64")
	}

	// PoV 2: Corrupted OrgPQSignatureB64 on a hybrid org cert must FAIL CLOSED.
	corrupted := validBundle
	sigBytes, _ := base64.StdEncoding.DecodeString(corrupted.Lease.OrgPQSignatureB64)
	sigBytes[0] ^= 0xFF
	corrupted.Lease.OrgPQSignatureB64 = base64.StdEncoding.EncodeToString(sigBytes)
	if err := VerifyDelegatedSeatChain(corrupted, rootEdPub, now); err == nil {
		t.Fatal("VULN-CORE-01: VerifyDelegatedSeatChain accepted hybrid bundle with corrupted org_pq_signature_b64")
	}
}

func TestHandleAcquireDelegatedSeatLeaseRejectsTTLHoursOverflow(t *testing.T) {
	t.Parallel()

	rootEdPub, rootEdPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	orgEdPub, orgEdPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	cert, err := IssueDelegatedOrgCert(rootEdPriv, "np-root-1", "dcert_1", "org_1", "Aero", orgEdPub, 5, now.Add(-time.Hour), now.Add(30*24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	alloc, err := NewDelegatedSeatAllocator(cert, orgEdPriv, rootEdPub, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	srv := &Server{delegatedSeats: alloc}
	sess := &Session{User: User{ID: "u1", Username: "alice", Role: RoleEngineer}}

	// 2562048 * time.Hour overflows int64 to a negative duration.
	body, _ := json.Marshal(map[string]any{"seat_id": "u1", "ttl_hours": 2562048})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/delegated-seats/lease", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	srv.handleAcquireDelegatedSeatLease(rec, req, sess)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("VULN-CORE-04: expected 400 Bad Request for overflowing ttl_hours=2562048, got %d (%s)", rec.Code, rec.Body.String())
	}
}
