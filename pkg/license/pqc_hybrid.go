package license

import (
	"crypto/ed25519"
	"crypto/mldsa"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/NullPunktsystems/Gongjang-core/pkg/crypto/pqc"
)

const licensePQContext = "nullpunkt.nplic.v2"

// SignHybrid signs a .nplic license payload with BOTH Ed25519 and FIPS 204
// ML-DSA-65 over the exact ASCII string kid + "." + payload_b64.
func SignHybrid(edPriv ed25519.PrivateKey, pqPriv *mldsa.PrivateKey, kid string, payload Payload) ([]byte, error) {
	if len(edPriv) != ed25519.PrivateKeySize {
		return nil, fmt.Errorf("license: invalid ed25519 private key length %d", len(edPriv))
	}
	if pqPriv == nil {
		return nil, errors.New("license: ml-dsa-65 private key is required for hybrid signing")
	}
	kid = strings.TrimSpace(kid)
	if kid == "" {
		return nil, errors.New("license: kid must not be empty")
	}

	payloadJSON, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("license: marshal payload: %w", err)
	}
	payloadB64 := base64.RawURLEncoding.EncodeToString(payloadJSON)

	signingInput := make([]byte, 0, len(kid)+1+len(payloadB64))
	signingInput = append(signingInput, kid...)
	signingInput = append(signingInput, '.')
	signingInput = append(signingInput, payloadB64...)

	edSig := ed25519.Sign(edPriv, signingInput)
	pqSig, err := pqPriv.Sign(rand.Reader, signingInput, &mldsa.Options{Context: licensePQContext})
	if err != nil {
		return nil, fmt.Errorf("license: ml-dsa-65 sign: %w", err)
	}

	env := File{
		KID:        kid,
		PayloadB64: payloadB64,
		SigB64:     base64.RawURLEncoding.EncodeToString(edSig),
		PQAlg:      pqc.AlgHybridSig,
		PQSigB64:   base64.RawURLEncoding.EncodeToString(pqSig),
	}
	out, err := json.MarshalIndent(env, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("license: marshal hybrid envelope: %w", err)
	}
	out = append(out, '\n')
	return out, nil
}

// verifyLicensePQ enforces fail-closed dual Ed25519 + ML-DSA-65 verification
// whenever a PQ key/policy is configured or PQ fields are present in the envelope.
// Legacy v1 Ed25519-only envelopes continue to pass when no PQ key/policy applies.
func verifyLicensePQ(entry KeyEntry, f File, signingInput []byte, requirePQ bool) error {
	pqPresent := strings.TrimSpace(f.PQSigB64) != "" || strings.TrimSpace(f.PQAlg) != ""
	pqRequired := requirePQ || entry.RequirePQ || len(entry.MLDSA65Pub) > 0
	if !pqRequired && !pqPresent {
		return nil
	}
	if len(entry.MLDSA65Pub) == 0 {
		return errors.New("ml-dsa-65 verification required or present, but keyring entry has no ML-DSA-65 public key")
	}
	if strings.TrimSpace(f.PQSigB64) == "" {
		return errors.New("missing required ml-dsa-65 signature")
	}
	if f.PQAlg != "" && f.PQAlg != pqc.AlgHybridSig {
		return fmt.Errorf("unsupported pq_alg %q", f.PQAlg)
	}
	pqSig, err := base64.RawURLEncoding.DecodeString(f.PQSigB64)
	if err != nil || len(pqSig) != pqc.MLDSA65SignatureSize {
		return errors.New("invalid ml-dsa-65 signature encoding or length")
	}
	pqPub, err := pqc.ParseMLDSA65PublicKey(entry.MLDSA65Pub)
	if err != nil {
		return errors.New("invalid keyring ml-dsa-65 public key")
	}
	if err := mldsa.Verify(pqPub, signingInput, pqSig, &mldsa.Options{Context: licensePQContext}); err != nil {
		return errors.New("ml-dsa-65 signature verification failed")
	}
	return nil
}
