package server

import (
	"crypto/ed25519"
	"crypto/mldsa"
	"crypto/rand"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/NullPunktsystems/Gongjang-core/pkg/crypto/pqc"
)

func TestDelegatedSeatsHybridPQMatrix(t *testing.T) {
	rootHK, err := pqc.GenerateHybridSignKey()
	if err != nil {
		t.Fatalf("GenerateHybridSignKey(root): %v", err)
	}
	rootVK, _ := rootHK.VerifyKey()

	orgHK, err := pqc.GenerateHybridSignKey()
	if err != nil {
		t.Fatalf("GenerateHybridSignKey(org): %v", err)
	}
	orgVK, _ := orgHK.VerifyKey()

	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	cert, err := IssueDelegatedOrgCertHybrid(
		rootHK.Ed25519, rootHK.MLDSA65,
		"np-root-pq-v2", "dcert_pq_1", "org_pq_1", "Nullpunkt PQ Org",
		orgVK.Ed25519, orgVK.MLDSA65,
		5, now.Add(-time.Hour), now.Add(30*24*time.Hour),
	)
	if err != nil {
		t.Fatalf("IssueDelegatedOrgCertHybrid: %v", err)
	}
	lease, err := SignDelegatedSeatLeaseHybrid(
		orgHK.Ed25519, orgHK.MLDSA65, cert,
		"lease_pq_1", "seat_1", 1,
		now.Add(-5*time.Minute), now.Add(12*time.Hour),
	)
	if err != nil {
		t.Fatalf("SignDelegatedSeatLeaseHybrid: %v", err)
	}
	bundle := DelegatedSeatBundle{OrgCert: cert, Lease: lease}

	// 1. Valid hybrid PASS.
	if err := VerifyDelegatedSeatChainHybrid(bundle, rootVK.Ed25519, rootVK.MLDSA65, now); err != nil {
		t.Fatalf("valid hybrid delegated chain failed: %v", err)
	}

	// 2. Stripped PQ sig on cert FAIL when rootPQPub provided.
	strippedCert := bundle
	strippedCert.OrgCert.RootPQSignatureB64 = ""
	if err := VerifyDelegatedSeatChainHybrid(strippedCert, rootVK.Ed25519, rootVK.MLDSA65, now); !errors.Is(err, ErrInvalidOrgCertSignature) {
		t.Fatalf("stripped cert PQ sig: got %v, want ErrInvalidOrgCertSignature", err)
	}

	// 3. Stripped PQ sig on lease FAIL.
	strippedLease := bundle
	strippedLease.Lease.OrgPQSignatureB64 = ""
	if err := VerifyDelegatedSeatChainHybrid(strippedLease, rootVK.Ed25519, rootVK.MLDSA65, now); !errors.Is(err, ErrInvalidLeaseSignature) {
		t.Fatalf("stripped lease PQ sig: got %v, want ErrInvalidLeaseSignature", err)
	}

	// 4. Corrupted Ed25519 sig on cert FAIL.
	badEd := bundle
	edBytes, _ := base64.StdEncoding.DecodeString(badEd.OrgCert.RootSignatureB64)
	edBytes[0] ^= 0x01
	badEd.OrgCert.RootSignatureB64 = base64.StdEncoding.EncodeToString(edBytes)
	if err := VerifyDelegatedSeatChainHybrid(badEd, rootVK.Ed25519, rootVK.MLDSA65, now); !errors.Is(err, ErrInvalidOrgCertSignature) {
		t.Fatalf("corrupted cert Ed25519: got %v, want ErrInvalidOrgCertSignature", err)
	}

	// 5. Corrupted ML-DSA-65 sig on lease FAIL.
	badPQ := bundle
	pqBytes, _ := base64.StdEncoding.DecodeString(badPQ.Lease.OrgPQSignatureB64)
	pqBytes[0] ^= 0x01
	badPQ.Lease.OrgPQSignatureB64 = base64.StdEncoding.EncodeToString(pqBytes)
	if err := VerifyDelegatedSeatChainHybrid(badPQ, rootVK.Ed25519, rootVK.MLDSA65, now); !errors.Is(err, ErrInvalidLeaseSignature) {
		t.Fatalf("corrupted lease ML-DSA-65: got %v, want ErrInvalidLeaseSignature", err)
	}

	// 6. Legacy v1 Ed25519-only chain PASS when rootPQPub == nil.
	legRootPub, legRootPriv, _ := ed25519.GenerateKey(rand.Reader)
	legOrgPub, legOrgPriv, _ := ed25519.GenerateKey(rand.Reader)
	legCert, err := IssueDelegatedOrgCert(legRootPriv, "root-v1", "dcert_v1", "org_v1", "Legacy", legOrgPub, 3, now.Add(-time.Hour), now.Add(24*time.Hour))
	if err != nil {
		t.Fatalf("IssueDelegatedOrgCert: %v", err)
	}
	legLease, err := SignDelegatedSeatLease(legOrgPriv, legCert, "lease_v1", "seat_v1", 1, now.Add(-time.Minute), now.Add(time.Hour))
	if err != nil {
		t.Fatalf("SignDelegatedSeatLease: %v", err)
	}
	if err := VerifyDelegatedSeatChainHybrid(DelegatedSeatBundle{OrgCert: legCert, Lease: legLease}, legRootPub, nil, now); err != nil {
		t.Fatalf("legacy v1 chain must pass when rootPQPub==nil: %v", err)
	}
}

func TestDesignSignOffHybridPQMatrix(t *testing.T) {
	hk, err := pqc.GenerateHybridSignKey()
	if err != nil {
		t.Fatalf("GenerateHybridSignKey: %v", err)
	}
	vk, _ := hk.VerifyKey()

	stepSHA, tdpSHA, _ := ComputeBundleDigestsFromBytes([]byte("ISO-10303-21;STEP"), []byte("TDP-BUNDLE"))
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)

	env, err := SignDesignBundleHybrid(hk.Ed25519, hk.MLDSA65, SignDesignBundleInput{
		ProjectID:  "proj_pq",
		Revision:   "rev-1",
		StepSHA256: stepSHA,
		TDPSHA256:  tdpSHA,
		SignerID:   "eng_1",
		SignerRole: "lead_engineer",
		SignedAt:   now,
	})
	if err != nil {
		t.Fatalf("SignDesignBundleHybrid: %v", err)
	}

	// 1. Valid hybrid PASS.
	if err := VerifyDesignSignOffHybrid(env, stepSHA, tdpSHA, vk.Ed25519, vk.MLDSA65); err != nil {
		t.Fatalf("valid hybrid signoff failed: %v", err)
	}

	// 2. Stripped PQ sig FAIL.
	stripped := env
	stripped.PQSignatureB64 = ""
	if err := VerifyDesignSignOffHybrid(stripped, stepSHA, tdpSHA, vk.Ed25519, vk.MLDSA65); !errors.Is(err, ErrSignOffInvalidSignature) {
		t.Fatalf("stripped PQ sig: got %v, want ErrSignOffInvalidSignature", err)
	}

	// 3. Corrupted Ed25519 FAIL.
	badEd := env
	edBytes, _ := base64.StdEncoding.DecodeString(badEd.SignatureB64)
	edBytes[0] ^= 0x01
	badEd.SignatureB64 = base64.StdEncoding.EncodeToString(edBytes)
	if err := VerifyDesignSignOffHybrid(badEd, stepSHA, tdpSHA, vk.Ed25519, vk.MLDSA65); !errors.Is(err, ErrSignOffInvalidSignature) {
		t.Fatalf("corrupted Ed25519: got %v, want ErrSignOffInvalidSignature", err)
	}

	// 4. Corrupted ML-DSA-65 FAIL.
	badPQ := env
	pqBytes, _ := base64.StdEncoding.DecodeString(badPQ.PQSignatureB64)
	pqBytes[0] ^= 0x01
	badPQ.PQSignatureB64 = base64.StdEncoding.EncodeToString(pqBytes)
	if err := VerifyDesignSignOffHybrid(badPQ, stepSHA, tdpSHA, vk.Ed25519, vk.MLDSA65); !errors.Is(err, ErrSignOffInvalidSignature) {
		t.Fatalf("corrupted ML-DSA-65: got %v, want ErrSignOffInvalidSignature", err)
	}

	// 4b. Silent classical downgrade (clearing PQ fields + setting AuthMethod="ed25519") MUST FAIL even with trustedPQPub==nil.
	downgraded := env
	downgraded.AuthMethod = SignOffAuthEd25519
	downgraded.PQPublicKeyB64 = ""
	downgraded.PQSignatureB64 = ""
	if err := VerifyDesignSignOff(downgraded, stepSHA, tdpSHA, vk.Ed25519); !errors.Is(err, ErrSignOffInvalidSignature) {
		t.Fatalf("silent downgrade must fail with ErrSignOffInvalidSignature, got %v", err)
	}

	// 4c. Swapping PQPublicKeyB64 + PQSignatureB64 with an attacker ML-DSA-65 keypair MUST FAIL even with trustedPQPub==nil.
	attackerPQ, err := mldsa.GenerateKey(mldsa.MLDSA65())
	if err != nil {
		t.Fatalf("mldsa.GenerateKey: %v", err)
	}
	swapped := env
	swapped.PQPublicKeyB64 = base64.StdEncoding.EncodeToString(attackerPQ.PublicKey().Bytes())
	attackerSig, err := attackerPQ.Sign(rand.Reader, canonicalDesignSignOffBytes(swapped), &mldsa.Options{Context: designSignOffPQContext})
	if err != nil {
		t.Fatalf("attackerPQ.Sign: %v", err)
	}
	swapped.PQSignatureB64 = base64.StdEncoding.EncodeToString(attackerSig)
	if err := VerifyDesignSignOff(swapped, stepSHA, tdpSHA, vk.Ed25519); !errors.Is(err, ErrSignOffInvalidSignature) {
		t.Fatalf("PQ key swap must fail with ErrSignOffInvalidSignature, got %v", err)
	}

	// 5. Legacy v1 Ed25519 sign-off PASS.
	legPub, legPriv, _ := ed25519.GenerateKey(rand.Reader)
	legEnv, err := SignDesignBundle(legPriv, SignDesignBundleInput{
		ProjectID:  "proj_v1",
		Revision:   "rev-1",
		StepSHA256: stepSHA,
		TDPSHA256:  tdpSHA,
		SignerID:   "eng_v1",
		SignerRole: "engineer",
		SignedAt:   now,
	})
	if err != nil {
		t.Fatalf("SignDesignBundle(legacy): %v", err)
	}
	if err := VerifyDesignSignOff(legEnv, stepSHA, tdpSHA, legPub); err != nil {
		t.Fatalf("legacy v1 signoff must pass: %v", err)
	}
}

func TestServerAndClientPQTLS13Config(t *testing.T) {
	srv, err := New(Config{ListenAddr: "127.0.0.1:0", Integrated: true})
	if err != nil {
		t.Fatalf("server.New: %v", err)
	}
	defer srv.Close()

	if srv.httpServer.TLSConfig == nil {
		t.Fatal("server httpServer.TLSConfig must not be nil")
	}
	if srv.httpServer.TLSConfig.MinVersion != tls.VersionTLS13 {
		t.Fatalf("server TLS MinVersion = %#x, want TLS 1.3", srv.httpServer.TLSConfig.MinVersion)
	}
	if !slices.Contains(srv.httpServer.TLSConfig.CurvePreferences, tls.X25519MLKEM768) {
		t.Fatalf("server TLS CurvePreferences %v missing X25519MLKEM768", srv.httpServer.TLSConfig.CurvePreferences)
	}

	cli := NewClient("https://127.0.0.1:8443")
	defer cli.Close()
	tr, ok := cli.httpClient.Transport.(*http.Transport)
	if !ok || tr == nil || tr.TLSClientConfig == nil {
		t.Fatal("client httpClient must configure PQ TLS transport")
	}
	if tr.TLSClientConfig.MinVersion != tls.VersionTLS13 {
		t.Fatalf("client TLS MinVersion = %#x, want TLS 1.3", tr.TLSClientConfig.MinVersion)
	}
	if !slices.Contains(tr.TLSClientConfig.CurvePreferences, tls.X25519MLKEM768) {
		t.Fatalf("client TLS CurvePreferences %v missing X25519MLKEM768", tr.TLSClientConfig.CurvePreferences)
	}
}
