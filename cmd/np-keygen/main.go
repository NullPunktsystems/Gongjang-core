// Command np-keygen is Nullpunkt's offline air-gapped Ed25519 key generator,
// enterprise/trial/sponsorship license signer, and .nplic verifier.
package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/NullPunktsystems/Gongjang-core/pkg/license"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("np-keygen", flag.ContinueOnError)
	fs.SetOutput(stderr)

	genKeys := fs.Bool("gen-keys", false, "generate a new Ed25519 keypair (add -pq for dual Ed25519+ML-DSA-65)")
	outPriv := fs.String("out-priv", "", "output path for 0600 private key (-gen-keys)")
	outPub := fs.String("out-pub", "", "output path for public key (-gen-keys)")
	pqMode := fs.Bool("pq", false, "also generate FIPS 204 ML-DSA-65 companion keypair (-gen-keys)")
	outPQPriv := fs.String("out-pq-priv", "", "optional output path for 0600 ML-DSA-65 seed (defaults to <out-priv>.mldsa65)")
	outPQPub := fs.String("out-pq-pub", "", "optional output path for ML-DSA-65 public key (defaults to <out-pub>.mldsa65)")

	signMode := fs.Bool("sign", false, "sign an offline .nplic license file")
	privPath := fs.String("key", "", "path to Ed25519 private key file (-sign)")
	pqPrivPath := fs.String("pq-key", "", "optional path to ML-DSA-65 private seed file for hybrid signing (-sign)")
	kid := fs.String("kid", "", "key identifier (default: master-offline-2026-v1)")
	tier := fs.String("tier", license.TierEnterprise, "license tier: pro | enterprise | eval_ent | trial_pro | trial_ent")
	seats := fs.Int("seats", 1, "concurrent/named seat limit (>= 1)")
	days := fs.Int("days", 365, "validity duration in days (>= 1)")
	serverEnabled := fs.Bool("server", false, "enable collaboration server (aperture-server / trace-server)")
	perpetual := fs.String("perpetual", "", "optional perpetual_max_build_date (RFC3339 or YYYY-MM-DD)")
	licID := fs.String("id", "", "optional license_id (auto-generated if omitted)")
	issuedAtStr := fs.String("issued-at", "", "optional issued_at RFC3339 override (defaults to current UTC time)")
	outPath := fs.String("out", "", "output .nplic file path (-sign)")

	verifyPath := fs.String("verify", "", "verify a .nplic file path")
	pubPath := fs.String("pub", "", "optional public key file override for -verify")
	pqPubPath := fs.String("pq-pub", "", "optional ML-DSA-65 public key file override for -verify")
	requirePQ := fs.Bool("require-pq", false, "fail verification unless ML-DSA-65 hybrid signature is present and valid")
	keyClass := fs.String("key-class", "", "key class for -gen-keys snippet or -verify -pub: online_pro | offline_master")
	nowStr := fs.String("now", "", "optional RFC3339 wall-clock override for -verify")
	buildTimeStr := fs.String("build-time", "", "optional RFC3339 BuildTimestamp override for -verify")

	if err := fs.Parse(args); err != nil {
		return 2
	}

	modes := 0
	if *genKeys {
		modes++
	}
	if *signMode {
		modes++
	}
	if strings.TrimSpace(*verifyPath) != "" {
		modes++
	}
	if modes != 1 {
		fmt.Fprintln(stderr, "error: specify exactly one mode: -gen-keys, -sign, or -verify <file.nplic>")
		fs.Usage()
		return 2
	}

	switch {
	case *genKeys:
		if err := cmdGenKeys(*outPriv, *outPub, *kid, *keyClass, *pqMode, *outPQPriv, *outPQPub, stdout); err != nil {
			fmt.Fprintf(stderr, "error: %v\n", err)
			return 1
		}
		return 0

	case *signMode:
		opts := signArgs{
			privPath:      *privPath,
			pqPrivPath:    *pqPrivPath,
			kid:           *kid,
			tier:          *tier,
			seats:         *seats,
			days:          *days,
			serverEnabled: *serverEnabled,
			perpetual:     *perpetual,
			licID:         *licID,
			issuedAtStr:   *issuedAtStr,
			outPath:       *outPath,
		}
		if err := cmdSign(opts, stdout); err != nil {
			fmt.Fprintf(stderr, "error: %v\n", err)
			return 1
		}
		return 0

	default:
		ok, err := cmdVerify(*verifyPath, *pubPath, *pqPubPath, *requirePQ, *kid, *keyClass, *nowStr, *buildTimeStr, stdout)
		if err != nil {
			fmt.Fprintf(stderr, "error: %v\n", err)
			return 1
		}
		if !ok {
			return 1
		}
		return 0
	}
}

func cmdGenKeys(outPriv, outPub, kid, keyClass string, pq bool, outPQPriv, outPQPub string, stdout io.Writer) error {
	outPriv = strings.TrimSpace(outPriv)
	outPub = strings.TrimSpace(outPub)
	if outPriv == "" || outPub == "" {
		return errors.New("-gen-keys requires both -out-priv <path> and -out-pub <path>")
	}
	kid = strings.TrimSpace(kid)
	if kid == "" {
		kid = license.DefaultOfflineMasterKID
	}
	resolvedClass, err := resolveKeyClass(keyClass, kid)
	if err != nil {
		return err
	}

	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return fmt.Errorf("generate ed25519 keypair: %w", err)
	}

	privHex := hex.EncodeToString(priv)
	privB64 := base64.RawURLEncoding.EncodeToString(priv)
	pubHex := hex.EncodeToString(pub)
	pubB64 := base64.RawURLEncoding.EncodeToString(pub)

	privFileContent := fmt.Sprintf(
		"# Nullpunkt Ed25519 Private Key (KEEP AIR-GAPPED / 0600)\n# kid: %s\n# key_class: %s\n# base64url: %s\n%s\n",
		kid, resolvedClass, privB64, privHex,
	)
	if err := writeAtomicFile(outPriv, []byte(privFileContent), 0o600); err != nil {
		return fmt.Errorf("write private key: %w", err)
	}

	pubFileContent := fmt.Sprintf(
		"# Nullpunkt Ed25519 Public Key\n# kid: %s\n# key_class: %s\n# base64url: %s\n%s\n",
		kid, resolvedClass, pubB64, pubHex,
	)
	if err := writeAtomicFile(outPub, []byte(pubFileContent), 0o644); err != nil {
		return fmt.Errorf("write public key: %w", err)
	}

	classExpr := "KeyClassOfflineMaster"
	if resolvedClass == license.KeyClassOnlinePro {
		classExpr = "KeyClassOnlinePro"
	}

	fmt.Fprintf(stdout, "Generated Ed25519 keypair for KID %q (%s)\n", kid, resolvedClass)
	fmt.Fprintf(stdout, "Private key (0600): %s\n", outPriv)
	fmt.Fprintf(stdout, "Public key  (0644): %s\n", outPub)
	fmt.Fprintf(stdout, "Public key hex:     %s\n", pubHex)
	fmt.Fprintf(stdout, "Public key b64url:  %s\n\n", pubB64)
	fmt.Fprintf(stdout, "// Go DefaultKeyring() snippet for pkg/license/license.go:\n")
	fmt.Fprintf(stdout, "%q: {\n\tKID:      %q,\n\tPubKey:   ed25519.PublicKey{%s},\n\tKeyClass: %s,\n},\n",
		kid, kid, formatGoByteSlice(pub), classExpr)
	if pq {
		if err := writePQCompanionKeys(outPriv, outPub, outPQPriv, outPQPub, kid, resolvedClass, stdout); err != nil {
			return err
		}
	}
	return nil
}

type signArgs struct {
	privPath      string
	pqPrivPath    string
	kid           string
	tier          string
	seats         int
	days          int
	serverEnabled bool
	perpetual     string
	licID         string
	issuedAtStr   string
	outPath       string
}

func cmdSign(a signArgs, stdout io.Writer) error {
	if strings.TrimSpace(a.privPath) == "" {
		return errors.New("-sign requires -key <privpath>")
	}
	if strings.TrimSpace(a.outPath) == "" {
		return errors.New("-sign requires -out <file.nplic>")
	}

	kid := strings.TrimSpace(a.kid)
	if kid == "" {
		kid = license.DefaultOfflineMasterKID
	}

	tier := strings.TrimSpace(a.tier)
	switch tier {
	case license.TierPro, license.TierEnterprise, license.TierEvalEnt, license.TierTrialPro, license.TierTrialEnt:
	default:
		return fmt.Errorf("invalid -tier %q (expected pro, enterprise, eval_ent, trial_pro, or trial_ent)", tier)
	}
	if a.seats < 1 {
		return fmt.Errorf("invalid -seats %d (must be >= 1)", a.seats)
	}
	if a.days < 1 {
		return fmt.Errorf("invalid -days %d (must be >= 1)", a.days)
	}

	priv, err := loadPrivateKey(a.privPath)
	if err != nil {
		return err
	}

	issuedAt := time.Now().UTC().Truncate(time.Second)
	if s := strings.TrimSpace(a.issuedAtStr); s != "" {
		t, err := time.Parse(time.RFC3339, s)
		if err != nil {
			return fmt.Errorf("invalid -issued-at RFC3339 timestamp %q: %w", s, err)
		}
		issuedAt = t.UTC()
	}
	validUntil := issuedAt.Add(time.Duration(a.days) * 24 * time.Hour)

	var perpetualPtr *string
	if p := strings.TrimSpace(a.perpetual); p != "" {
		if _, err := time.Parse(time.RFC3339, p); err != nil {
			if _, dErr := time.Parse("2006-01-02", p); dErr != nil {
				return fmt.Errorf("invalid -perpetual timestamp %q (expected RFC3339 or YYYY-MM-DD): %w", p, err)
			}
		}
		perpetualPtr = &p
	}

	licID := strings.TrimSpace(a.licID)
	if licID == "" {
		var rnd [8]byte
		if _, err := rand.Read(rnd[:]); err != nil {
			return fmt.Errorf("generate license_id: %w", err)
		}
		licID = "lic_" + hex.EncodeToString(rnd[:])
	}

	payload := license.Payload{
		LicenseID:             licID,
		Tier:                  tier,
		Seats:                 a.seats,
		IssuedAt:              issuedAt.Format(time.RFC3339),
		ValidUntil:            validUntil.Format(time.RFC3339),
		PerpetualMaxBuildDate: perpetualPtr,
		ServerEnabled:         a.serverEnabled,
	}

	var signedBytes []byte
	if strings.TrimSpace(a.pqPrivPath) != "" {
		pqPriv, err := loadMLDSA65PrivateKey(a.pqPrivPath)
		if err != nil {
			return err
		}
		signedBytes, err = license.SignHybrid(priv, pqPriv, kid, payload)
		if err != nil {
			return err
		}
	} else {
		signedBytes, err = license.Sign(priv, kid, payload)
		if err != nil {
			return err
		}
	}

	if err := writeAtomicFile(a.outPath, signedBytes, 0o600); err != nil {
		return fmt.Errorf("write .nplic file: %w", err)
	}

	fmt.Fprintf(stdout, "Signed .nplic written to %s (id=%s kid=%s tier=%s seats=%d valid_until=%s server=%t)\n",
		a.outPath, payload.LicenseID, kid, payload.Tier, payload.Seats, payload.ValidUntil, payload.ServerEnabled)
	return nil
}

func cmdVerify(verifyPath, pubPath, pqPubPath string, requirePQ bool, kidOverride, keyClass, nowStr, buildTimeStr string, stdout io.Writer) (bool, error) {
	raw, err := os.ReadFile(verifyPath)
	if err != nil {
		return false, fmt.Errorf("read %s: %w", verifyPath, err)
	}

	var opts license.VerifyOptions
	opts.RequirePQ = requirePQ
	if s := strings.TrimSpace(nowStr); s != "" {
		t, err := time.Parse(time.RFC3339, s)
		if err != nil {
			return false, fmt.Errorf("invalid -now RFC3339 %q: %w", s, err)
		}
		opts.Now = t.UTC()
	}
	if s := strings.TrimSpace(buildTimeStr); s != "" {
		t, err := time.Parse(time.RFC3339, s)
		if err != nil {
			return false, fmt.Errorf("invalid -build-time RFC3339 %q: %w", s, err)
		}
		opts.BuildTime = t.UTC()
	}

	if strings.TrimSpace(pubPath) != "" {
		pub, err := loadPublicKey(pubPath)
		if err != nil {
			return false, err
		}
		targetKID := strings.TrimSpace(kidOverride)
		if targetKID == "" {
			targetKID = peekEnvelopeKID(raw)
		}
		if targetKID == "" {
			targetKID = license.DefaultOfflineMasterKID
		}
		resolvedClass, err := resolveKeyClass(keyClass, targetKID)
		if err != nil {
			return false, err
		}
		var pqPubBytes []byte
		if strings.TrimSpace(pqPubPath) != "" {
			pqPub, err := loadMLDSA65PublicKey(pqPubPath)
			if err != nil {
				return false, err
			}
			pqPubBytes = pqPub.Bytes()
		}
		opts.Keyring = license.Keyring{
			targetKID: {
				KID:        targetKID,
				PubKey:     pub,
				MLDSA65Pub: pqPubBytes,
				RequirePQ:  requirePQ,
				KeyClass:   resolvedClass,
			},
		}
	}

	st := license.VerifyBytes(raw, opts)
	st.Source = verifyPath

	fmt.Fprintf(stdout, "code=%s valid=%t unlocked=%t perpetual_fallback=%t kid=%s key_class=%s\n",
		st.Code, st.Valid, st.Unlocked, st.PerpetualFallback, st.KID, st.KeyClass)
	if st.Payload != nil {
		perp := "none"
		if st.Payload.PerpetualMaxBuildDate != nil {
			perp = *st.Payload.PerpetualMaxBuildDate
		}
		fmt.Fprintf(stdout, "license_id=%s tier=%s seats=%d server_enabled=%t issued_at=%s valid_until=%s perpetual_max_build_date=%s\n",
			st.Payload.LicenseID, st.Payload.Tier, st.Payload.Seats, st.Payload.ServerEnabled,
			st.Payload.IssuedAt, st.Payload.ValidUntil, perp)
	}
	if st.Message != "" {
		fmt.Fprintf(stdout, "message=%s\n", st.Message)
	}
	return st.Valid && st.Code == license.CodeOK, nil
}

func resolveKeyClass(keyClass, kid string) (string, error) {
	kc := strings.TrimSpace(keyClass)
	if kc == "" {
		if def, ok := license.DefaultKeyring()[kid]; ok {
			return def.KeyClass, nil
		}
		if strings.Contains(strings.ToLower(kid), "online") {
			return license.KeyClassOnlinePro, nil
		}
		return license.KeyClassOfflineMaster, nil
	}
	switch kc {
	case license.KeyClassOnlinePro, license.KeyClassOfflineMaster:
		return kc, nil
	default:
		return "", fmt.Errorf("invalid -key-class %q (expected online_pro or offline_master)", kc)
	}
}

func peekEnvelopeKID(raw []byte) string {
	clean := bytes.TrimSpace(bytes.TrimPrefix(bytes.TrimSpace(raw), []byte{0xEF, 0xBB, 0xBF}))
	var env license.File
	if err := json.Unmarshal(clean, &env); err != nil {
		return ""
	}
	return env.KID
}

func loadPrivateKey(path string) (ed25519.PrivateKey, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read private key %s: %w", path, err)
	}
	if len(raw) == ed25519.PrivateKeySize {
		return ed25519.PrivateKey(bytes.Clone(raw)), nil
	}
	token := extractKeyToken(raw)
	if token == "" {
		return nil, fmt.Errorf("private key file %s is empty", path)
	}
	if b, err := hex.DecodeString(token); err == nil {
		switch len(b) {
		case ed25519.PrivateKeySize:
			return ed25519.PrivateKey(b), nil
		case ed25519.SeedSize:
			return ed25519.NewKeyFromSeed(b), nil
		}
	}
	for _, enc := range []*base64.Encoding{base64.RawURLEncoding, base64.URLEncoding, base64.RawStdEncoding, base64.StdEncoding} {
		if b, err := enc.DecodeString(token); err == nil {
			switch len(b) {
			case ed25519.PrivateKeySize:
				return ed25519.PrivateKey(b), nil
			case ed25519.SeedSize:
				return ed25519.NewKeyFromSeed(b), nil
			}
		}
	}
	return nil, fmt.Errorf("invalid Ed25519 private key in %s (expected 64-byte key or 32-byte seed in hex/base64)", path)
}

func loadPublicKey(path string) (ed25519.PublicKey, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read public key %s: %w", path, err)
	}
	if len(raw) == ed25519.PublicKeySize {
		return ed25519.PublicKey(bytes.Clone(raw)), nil
	}
	token := extractKeyToken(raw)
	if token == "" {
		return nil, fmt.Errorf("public key file %s is empty", path)
	}
	if b, err := hex.DecodeString(token); err == nil && len(b) == ed25519.PublicKeySize {
		return ed25519.PublicKey(b), nil
	}
	for _, enc := range []*base64.Encoding{base64.RawURLEncoding, base64.URLEncoding, base64.RawStdEncoding, base64.StdEncoding} {
		if b, err := enc.DecodeString(token); err == nil && len(b) == ed25519.PublicKeySize {
			return ed25519.PublicKey(b), nil
		}
	}
	return nil, fmt.Errorf("invalid Ed25519 public key in %s (expected 32-byte key in hex/base64)", path)
}

func extractKeyToken(raw []byte) string {
	var out strings.Builder
	for _, line := range strings.Split(string(raw), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		out.WriteString(trimmed)
	}
	return out.String()
}

func formatGoByteSlice(b []byte) string {
	parts := make([]string, len(b))
	for i, v := range b {
		parts[i] = fmt.Sprintf("0x%02x", v)
	}
	return strings.Join(parts, ", ")
}

func writeAtomicFile(destPath string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(destPath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".np-keygen-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, destPath); err != nil {
		return err
	}
	cleanup = false
	return nil
}
