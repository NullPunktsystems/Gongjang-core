package server

import (
	"crypto/ed25519"
	"crypto/mldsa"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/NullPunktsystems/Gongjang-core/pkg/crypto/pqc"
)

const designSignOffPQContext = "nullpunkt.design_signoff.v2"

// SignDesignBundleHybrid signs frozen STEP + TDP digests with BOTH Ed25519 and
// FIPS 204 ML-DSA-65.
func SignDesignBundleHybrid(edPriv ed25519.PrivateKey, pqPriv *mldsa.PrivateKey, in SignDesignBundleInput) (DesignSignOffEnvelope, error) {
	if len(edPriv) != ed25519.PrivateKeySize {
		return DesignSignOffEnvelope{}, errors.New("signoff: invalid Ed25519 private key length")
	}
	if pqPriv == nil {
		return DesignSignOffEnvelope{}, errors.New("signoff: invalid ML-DSA-65 private key")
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
	if authMethod == "" || authMethod == SignOffAuthEd25519 {
		authMethod = SignOffAuthHybrid
	} else if authMethod == SignOffAuthPasskeyEd25519 {
		authMethod = SignOffAuthPasskeyHybrid
	}
	if authMethod != SignOffAuthHybrid && authMethod != SignOffAuthPasskeyHybrid {
		return DesignSignOffEnvelope{}, fmt.Errorf("signoff: unsupported hybrid auth_method %q", authMethod)
	}
	signedAt := in.SignedAt
	if signedAt.IsZero() {
		signedAt = time.Now().UTC()
	}
	edPub, ok := edPriv.Public().(ed25519.PublicKey)
	if !ok {
		return DesignSignOffEnvelope{}, errors.New("signoff: invalid Ed25519 private key")
	}
	pqPub := pqPriv.PublicKey().Bytes()

	env := DesignSignOffEnvelope{
		Schema:         DesignSignOffSchema,
		ProjectID:      projID,
		Revision:       rev,
		Standard:       standard,
		StepSHA256:     strings.ToLower(strings.TrimSpace(in.StepSHA256)),
		TDPSHA256:      strings.ToLower(strings.TrimSpace(in.TDPSHA256)),
		BundleSHA256:   bundleSHA,
		SignerID:       signerID,
		SignerRole:     signerRole,
		AuthMethod:     authMethod,
		PublicKeyB64:   base64.StdEncoding.EncodeToString(edPub),
		PQPublicKeyB64: base64.StdEncoding.EncodeToString(pqPub),
		SignedAt:       signedAt.UTC().Format(time.RFC3339),
	}
	msg := canonicalDesignSignOffBytes(env)
	edSig := ed25519.Sign(edPriv, msg)
	pqSig, err := pqPriv.Sign(rand.Reader, msg, &mldsa.Options{Context: designSignOffPQContext})
	if err != nil {
		return DesignSignOffEnvelope{}, fmt.Errorf("signoff: ml-dsa-65 sign: %w", err)
	}
	env.SignatureB64 = base64.StdEncoding.EncodeToString(edSig)
	env.PQSignatureB64 = base64.StdEncoding.EncodeToString(pqSig)
	return env, nil
}

// VerifyDesignSignOffHybrid verifies Contract B schema, digests, Ed25519 signature,
// and fail-closed ML-DSA-65 verification whenever trustedPQPub != nil, auth_method is
// hybrid, or PQ fields are present on env.
func VerifyDesignSignOffHybrid(
	env DesignSignOffEnvelope,
	expectedStepSHA, expectedTDPSHA string,
	trustedEdPub ed25519.PublicKey,
	trustedPQPub *mldsa.PublicKey,
) error {
	if err := verifyDesignSignOffCore(env, expectedStepSHA, expectedTDPSHA, trustedEdPub); err != nil {
		return err
	}
	isHybridAuth := env.AuthMethod == SignOffAuthHybrid || env.AuthMethod == SignOffAuthPasskeyHybrid
	pqPresent := isHybridAuth || strings.TrimSpace(env.PQPublicKeyB64) != "" || strings.TrimSpace(env.PQSignatureB64) != ""
	if trustedPQPub == nil && !pqPresent {
		return nil
	}
	pqPubBytes, err := base64.StdEncoding.DecodeString(strings.TrimSpace(env.PQPublicKeyB64))
	if err != nil || len(pqPubBytes) != pqc.MLDSA65PublicKeySize {
		return fmt.Errorf("%w: invalid pq_public_key_b64", ErrSignOffInvalidSignature)
	}
	if trustedPQPub != nil && subtle.ConstantTimeCompare(pqPubBytes, trustedPQPub.Bytes()) != 1 {
		return ErrSignOffUntrustedSigner
	}
	pqPub, err := pqc.ParseMLDSA65PublicKey(pqPubBytes)
	if err != nil {
		return fmt.Errorf("%w: invalid pq_public_key_b64", ErrSignOffInvalidSignature)
	}
	pqSigBytes, err := base64.StdEncoding.DecodeString(strings.TrimSpace(env.PQSignatureB64))
	if err != nil || len(pqSigBytes) != pqc.MLDSA65SignatureSize {
		return fmt.Errorf("%w: missing or invalid pq_signature_b64", ErrSignOffInvalidSignature)
	}
	if err := mldsa.Verify(pqPub, canonicalDesignSignOffBytes(env), pqSigBytes, &mldsa.Options{Context: designSignOffPQContext}); err != nil {
		return ErrSignOffInvalidSignature
	}
	return nil
}
