package main

import (
	"crypto"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	webauthnChallengeTTL = 5 * time.Minute
	coseAlgES256         = -7
	coseAlgEdDSA         = -8
	coseAlgRS256         = -257
	cborMaxDepth         = 16
	cborMaxItems         = 256
)

var (
	errWebAuthnInvalid = errors.New("invalid webauthn payload")
	errWebAuthnCloned  = errors.New("cloned authenticator detected")
)

// --- Minimal Bounds-Checked CBOR Decoder (RFC 8949) ---

type cborDecoder struct {
	b   []byte
	pos int
}

func decodeCBORItem(data []byte) (any, int, error) {
	d := &cborDecoder{b: data}
	v, err := d.readItem(0)
	return v, d.pos, err
}

func (d *cborDecoder) readUint(ai byte) (uint64, error) {
	switch {
	case ai < 24:
		return uint64(ai), nil
	case ai == 24:
		if d.pos+1 > len(d.b) {
			return 0, errWebAuthnInvalid
		}
		v := uint64(d.b[d.pos])
		d.pos++
		return v, nil
	case ai == 25:
		if d.pos+2 > len(d.b) {
			return 0, errWebAuthnInvalid
		}
		v := uint64(binary.BigEndian.Uint16(d.b[d.pos : d.pos+2]))
		d.pos += 2
		return v, nil
	case ai == 26:
		if d.pos+4 > len(d.b) {
			return 0, errWebAuthnInvalid
		}
		v := uint64(binary.BigEndian.Uint32(d.b[d.pos : d.pos+4]))
		d.pos += 4
		return v, nil
	case ai == 27:
		if d.pos+8 > len(d.b) {
			return 0, errWebAuthnInvalid
		}
		v := binary.BigEndian.Uint64(d.b[d.pos : d.pos+8])
		d.pos += 8
		return v, nil
	default:
		return 0, errWebAuthnInvalid
	}
}

func (d *cborDecoder) readItem(depth int) (any, error) {
	if depth > cborMaxDepth || d.pos >= len(d.b) {
		return nil, errWebAuthnInvalid
	}
	hdr := d.b[d.pos]
	d.pos++
	major := hdr >> 5
	ai := hdr & 0x1f

	switch major {
	case 0: // unsigned int -> int64
		u, err := d.readUint(ai)
		if err != nil || u > (1<<63-1) {
			return nil, errWebAuthnInvalid
		}
		return int64(u), nil
	case 1: // negative int -> -1 - u
		u, err := d.readUint(ai)
		if err != nil || u > (1<<63-1) {
			return nil, errWebAuthnInvalid
		}
		return int64(-1) - int64(u), nil
	case 2: // byte string
		n, err := d.readUint(ai)
		if err != nil || n > uint64(len(d.b)-d.pos) {
			return nil, errWebAuthnInvalid
		}
		out := make([]byte, n)
		copy(out, d.b[d.pos:d.pos+int(n)])
		d.pos += int(n)
		return out, nil
	case 3: // text string
		n, err := d.readUint(ai)
		if err != nil || n > uint64(len(d.b)-d.pos) {
			return nil, errWebAuthnInvalid
		}
		out := string(d.b[d.pos : d.pos+int(n)])
		d.pos += int(n)
		return out, nil
	case 4: // array
		n, err := d.readUint(ai)
		if err != nil || n > cborMaxItems || n > uint64(len(d.b)-d.pos) {
			return nil, errWebAuthnInvalid
		}
		arr := make([]any, 0, n)
		for i := uint64(0); i < n; i++ {
			item, err := d.readItem(depth + 1)
			if err != nil {
				return nil, err
			}
			arr = append(arr, item)
		}
		return arr, nil
	case 5: // map
		n, err := d.readUint(ai)
		if err != nil || n > cborMaxItems || n > uint64(len(d.b)-d.pos) {
			return nil, errWebAuthnInvalid
		}
		m := make(map[any]any, n)
		for i := uint64(0); i < n; i++ {
			k, err := d.readItem(depth + 1)
			if err != nil {
				return nil, err
			}
			v, err := d.readItem(depth + 1)
			if err != nil {
				return nil, err
			}
			switch k.(type) {
			case string, int64:
				m[k] = v
			default:
				return nil, errWebAuthnInvalid
			}
		}
		return m, nil
	case 6: // tag
		if _, err := d.readUint(ai); err != nil {
			return nil, err
		}
		return d.readItem(depth + 1)
	case 7: // simple/float
		switch ai {
		case 20:
			return false, nil
		case 21:
			return true, nil
		case 22, 23:
			return nil, nil
		case 24:
			if d.pos+1 > len(d.b) {
				return nil, errWebAuthnInvalid
			}
			d.pos++
			return nil, nil
		case 25:
			if d.pos+2 > len(d.b) {
				return nil, errWebAuthnInvalid
			}
			d.pos += 2
			return nil, nil
		case 26:
			if d.pos+4 > len(d.b) {
				return nil, errWebAuthnInvalid
			}
			d.pos += 4
			return nil, nil
		case 27:
			if d.pos+8 > len(d.b) {
				return nil, errWebAuthnInvalid
			}
			d.pos += 8
			return nil, nil
		default:
			if ai < 20 {
				return nil, nil
			}
			return nil, errWebAuthnInvalid
		}
	default:
		return nil, errWebAuthnInvalid
	}
}

// --- COSE Key & WebAuthn Parsing ---

func parseCOSEPublicKey(cborBytes []byte) (alg int, pkixB64 string, err error) {
	item, _, err := decodeCBORItem(cborBytes)
	if err != nil {
		return 0, "", errWebAuthnInvalid
	}
	m, ok := item.(map[any]any)
	if !ok {
		return 0, "", errWebAuthnInvalid
	}
	kty, ok1 := m[int64(1)].(int64)
	alg64, ok2 := m[int64(3)].(int64)
	if !ok1 || !ok2 {
		return 0, "", errWebAuthnInvalid
	}

	var pub any
	switch int(alg64) {
	case coseAlgES256:
		crv, _ := m[int64(-1)].(int64)
		x, _ := m[int64(-2)].([]byte)
		y, _ := m[int64(-3)].([]byte)
		if kty != 2 || crv != 1 || len(x) != 32 || len(y) != 32 {
			return 0, "", errWebAuthnInvalid
		}
		uncompressed := make([]byte, 65)
		uncompressed[0] = 0x04
		copy(uncompressed[1:33], x)
		copy(uncompressed[33:65], y)
		if _, err := ecdh.P256().NewPublicKey(uncompressed); err != nil {
			return 0, "", errWebAuthnInvalid
		}
		pub = &ecdsa.PublicKey{
			Curve: elliptic.P256(),
			X:     new(big.Int).SetBytes(x),
			Y:     new(big.Int).SetBytes(y),
		}
	case coseAlgEdDSA:
		crv, _ := m[int64(-1)].(int64)
		x, _ := m[int64(-2)].([]byte)
		if kty != 1 || crv != 6 || len(x) != ed25519.PublicKeySize {
			return 0, "", errWebAuthnInvalid
		}
		pub = ed25519.PublicKey(x)
	case coseAlgRS256:
		nBytes, _ := m[int64(-1)].([]byte)
		eBytes, _ := m[int64(-2)].([]byte)
		if kty != 3 || len(nBytes) == 0 || len(eBytes) == 0 || len(eBytes) > 8 {
			return 0, "", errWebAuthnInvalid
		}
		nBig := new(big.Int).SetBytes(nBytes)
		eBig := new(big.Int).SetBytes(eBytes)
		if nBig.BitLen() < 2048 || !eBig.IsInt64() {
			return 0, "", errWebAuthnInvalid
		}
		eVal := int(eBig.Int64())
		if eVal < 3 || eVal%2 == 0 {
			return 0, "", errWebAuthnInvalid
		}
		pub = &rsa.PublicKey{N: nBig, E: eVal}
	default:
		return 0, "", fmt.Errorf("unsupported cose algorithm %d", alg64)
	}

	der, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		return 0, "", err
	}
	return int(alg64), base64.StdEncoding.EncodeToString(der), nil
}

func verifyCOSEAssertion(alg int, pkixB64 string, authData, clientDataJSON, signature []byte) bool {
	der, err := base64.StdEncoding.DecodeString(pkixB64)
	if err != nil {
		return false
	}
	pub, err := x509.ParsePKIXPublicKey(der)
	if err != nil {
		return false
	}
	clientHash := sha256.Sum256(clientDataJSON)
	signed := make([]byte, len(authData)+len(clientHash))
	copy(signed, authData)
	copy(signed[len(authData):], clientHash[:])

	switch alg {
	case coseAlgES256:
		ecPub, ok := pub.(*ecdsa.PublicKey)
		if !ok {
			return false
		}
		digest := sha256.Sum256(signed)
		return ecdsa.VerifyASN1(ecPub, digest[:], signature)
	case coseAlgEdDSA:
		edPub, ok := pub.(ed25519.PublicKey)
		if !ok {
			return false
		}
		return ed25519.Verify(edPub, signed, signature)
	case coseAlgRS256:
		rsaPub, ok := pub.(*rsa.PublicKey)
		if !ok {
			return false
		}
		digest := sha256.Sum256(signed)
		return rsa.VerifyPKCS1v15(rsaPub, crypto.SHA256, digest[:], signature) == nil
	default:
		return false
	}
}

func decodeBase64URL(s string) ([]byte, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, errWebAuthnInvalid
	}
	if b, err := base64.RawURLEncoding.DecodeString(s); err == nil {
		return b, nil
	}
	return base64.URLEncoding.DecodeString(s)
}

func (s *Server) webauthnRPID(r *http.Request) string {
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin != "" && s.isAllowedWebAuthnOrigin(origin) {
		if u, err := url.Parse(origin); err == nil && u.Hostname() != "" {
			return u.Hostname()
		}
	}
	if u, err := url.Parse(strings.TrimSpace(s.cfg.PortalBaseURL)); err == nil && u.Hostname() != "" {
		return u.Hostname()
	}
	return "localhost"
}

func (s *Server) isAllowedWebAuthnOrigin(origin string) bool {
	origin = strings.TrimSpace(origin)
	if origin == "" {
		return false
	}
	if s.isAllowedOrigin(origin) {
		return true
	}
	if u, err := url.Parse(strings.TrimSpace(s.cfg.PortalBaseURL)); err == nil && u.Scheme != "" && u.Host != "" {
		if origin == u.Scheme+"://"+u.Host {
			return true
		}
	}
	return false
}

type webauthnClientData struct {
	Type      string `json:"type"`
	Challenge string `json:"challenge"`
	Origin    string `json:"origin"`
}

func (s *Server) verifyClientDataAndRP(rawClientData []byte, expectedType, expectedChallenge string, authData []byte) (flags byte, signCount uint32, err error) {
	if len(authData) < 37 {
		return 0, 0, errWebAuthnInvalid
	}
	var cd webauthnClientData
	if err := json.Unmarshal(rawClientData, &cd); err != nil {
		return 0, 0, errWebAuthnInvalid
	}
	if cd.Type != expectedType {
		return 0, 0, errWebAuthnInvalid
	}
	if subtle.ConstantTimeCompare([]byte(strings.TrimRight(cd.Challenge, "=")), []byte(strings.TrimRight(expectedChallenge, "="))) != 1 {
		return 0, 0, errWebAuthnInvalid
	}
	if !s.isAllowedWebAuthnOrigin(cd.Origin) {
		return 0, 0, errWebAuthnInvalid
	}
	u, err := url.Parse(cd.Origin)
	if err != nil || u.Hostname() == "" {
		return 0, 0, errWebAuthnInvalid
	}
	wantRPHash := sha256.Sum256([]byte(u.Hostname()))
	if subtle.ConstantTimeCompare(authData[:32], wantRPHash[:]) != 1 {
		return 0, 0, errWebAuthnInvalid
	}
	flags = authData[32]
	if flags&0x01 == 0 { // User Present (UP) bit required
		return 0, 0, errWebAuthnInvalid
	}
	signCount = binary.BigEndian.Uint32(authData[33:37])
	return flags, signCount, nil
}

func generateWebAuthnChallenge() (string, error) {
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw[:]), nil
}

// --- HTTP Handlers ---

func (s *Server) handlePasskeyRegisterBegin(w http.ResponseWriter, r *http.Request) {
	if !s.checkCSRF(w, r) {
		return
	}
	u, sess, _, err := s.authenticateWebSessionFull(r)
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthenticated"})
		return
	}
	if _, ok := s.enforceMFANotPending(w, r, u, sess); !ok {
		return
	}
	challenge, err := generateWebAuthnChallenge()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal_error"})
		return
	}
	chalID, err := s.store.CreateWebAuthnChallenge(r.Context(), u.ID, "register", challenge, webauthnChallengeTTL, s.now())
	if err != nil {
		s.logger().Error("create webauthn register challenge failed", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal_error"})
		return
	}
	existing, _ := s.store.ListUserWebAuthnCredentials(r.Context(), u.ID)
	exclude := make([]map[string]any, 0, len(existing))
	for _, c := range existing {
		exclude = append(exclude, map[string]any{
			"type": "public-key",
			"id":   c.CredentialID,
		})
	}
	userName := firstNonEmpty(u.Email, u.LoginHandle, u.ID)
	displayName := firstNonEmpty(u.Name, userName)

	writeJSON(w, http.StatusOK, map[string]any{
		"challenge_id": chalID,
		"publicKey": map[string]any{
			"challenge": challenge,
			"rp": map[string]string{
				"name": "Nullpunkt Systems",
				"id":   s.webauthnRPID(r),
			},
			"user": map[string]string{
				"id":          base64.RawURLEncoding.EncodeToString([]byte(u.ID)),
				"name":        userName,
				"displayName": displayName,
			},
			"pubKeyCredParams": []map[string]any{
				{"type": "public-key", "alg": coseAlgES256},
				{"type": "public-key", "alg": coseAlgEdDSA},
				{"type": "public-key", "alg": coseAlgRS256},
			},
			"timeout":            300000,
			"attestation":        "none",
			"excludeCredentials": exclude,
			"authenticatorSelection": map[string]any{
				"residentKey":      "preferred",
				"userVerification": "preferred",
			},
		},
	})
}

type passkeyRegisterFinishRequest struct {
	ChallengeID string `json:"challenge_id"`
	Name        string `json:"name"`
	Credential  struct {
		ID         string   `json:"id"`
		RawID      string   `json:"rawId"`
		Type       string   `json:"type"`
		Transports []string `json:"transports"`
		Response   struct {
			ClientDataJSON    string `json:"clientDataJSON"`
			AttestationObject string `json:"attestationObject"`
		} `json:"response"`
	} `json:"credential"`
}

func (s *Server) handlePasskeyRegisterFinish(w http.ResponseWriter, r *http.Request) {
	if !s.checkCSRF(w, r) {
		return
	}
	u, sess, _, err := s.authenticateWebSessionFull(r)
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthenticated"})
		return
	}
	if _, ok := s.enforceMFANotPending(w, r, u, sess); !ok {
		return
	}
	var req passkeyRegisterFinishRequest
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_json"})
		return
	}
	now := s.now()
	ch, err := s.store.ConsumeWebAuthnChallenge(r.Context(), req.ChallengeID, "register", now)
	if errors.Is(err, ErrTokenInvalid) {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid_or_expired_challenge"})
		return
	}
	if err != nil {
		s.logger().Error("consume register challenge failed", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal_error"})
		return
	}
	if ch == nil || ch.UserID != u.ID {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid_or_expired_challenge"})
		return
	}

	clientDataRaw, err := decodeBase64URL(req.Credential.Response.ClientDataJSON)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_client_data"})
		return
	}
	attObjRaw, err := decodeBase64URL(req.Credential.Response.AttestationObject)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_attestation_object"})
		return
	}
	attItem, _, err := decodeCBORItem(attObjRaw)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_attestation_cbor"})
		return
	}
	attMap, ok := attItem.(map[any]any)
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_attestation_map"})
		return
	}
	authData, ok := attMap["authData"].([]byte)
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "missing_auth_data"})
		return
	}
	flags, signCount, err := s.verifyClientDataAndRP(clientDataRaw, "webauthn.create", ch.ChallengeB64, authData)
	if err != nil || flags&0x40 == 0 || len(authData) < 55 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_attestation_data"})
		return
	}
	credIDLen := int(binary.BigEndian.Uint16(authData[53:55]))
	if credIDLen <= 0 || credIDLen > 1023 || 55+credIDLen >= len(authData) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_credential_id"})
		return
	}
	credIDBytes := authData[55 : 55+credIDLen]
	credIDB64 := base64.RawURLEncoding.EncodeToString(credIDBytes)
	coseKeyBytes := authData[55+credIDLen:]

	alg, pkixB64, err := parseCOSEPublicKey(coseKeyBytes)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unsupported_or_invalid_public_key"})
		return
	}

	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = "Passkey"
	}
	if len(name) > 64 {
		name = name[:64]
	}
	cred, err := s.store.InsertWebAuthnCredential(r.Context(), WebAuthnCredential{
		UserID:       u.ID,
		CredentialID: credIDB64,
		Name:         name,
		Alg:          alg,
		PublicKeyB64: pkixB64,
		SignCount:    signCount,
		Transports:   strings.Join(req.Credential.Transports, ","),
		CreatedAt:    now.UTC().Format(time.RFC3339),
	})
	if err != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "credential_already_registered"})
		return
	}

	_ = s.store.MarkSessionMFAVerified(r.Context(), sess.SessionID, "passkey", now)
	recoveryCodes, err := s.ensureInitialRecoveryCodes(r.Context(), u.ID, now)
	if err != nil {
		s.logger().Error("generate initial recovery codes failed", "err", err)
	}

	resp := map[string]any{
		"ok": true,
		"passkey": map[string]any{
			"id":         cred.ID,
			"name":       cred.Name,
			"created_at": cred.CreatedAt,
		},
	}
	if len(recoveryCodes) > 0 {
		resp["recovery_codes"] = recoveryCodes
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleDeletePasskey(w http.ResponseWriter, r *http.Request) {
	if !s.checkCSRF(w, r) {
		return
	}
	u, sess, _, err := s.authenticateWebSessionFull(r)
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthenticated"})
		return
	}
	pol, ok := s.enforceMFANotPending(w, r, u, sess)
	if !ok {
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "missing_passkey_id"})
		return
	}
	if pol.MFARequiredByPolicy && pol.PasskeyCount <= 1 && !pol.TOTPEnabled {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "cannot_remove_last_required_mfa"})
		return
	}
	if err := s.store.DeleteWebAuthnCredential(r.Context(), u.ID, id); err != nil {
		if errors.Is(err, ErrNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "passkey_not_found"})
			return
		}
		s.logger().Error("delete passkey failed", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal_error"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true})
}

type passkeyLoginBeginRequest struct {
	Identifier string `json:"identifier"`
}

func (s *Server) handlePasskeyLoginBegin(w http.ResponseWriter, r *http.Request) {
	if !s.checkRateLimit(w, r, s.refreshLimiter) {
		return
	}
	var req passkeyLoginBeginRequest
	if r.Body != nil && r.ContentLength != 0 {
		if err := decodeJSONBody(w, r, &req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_json"})
			return
		}
	}

	var scopedUserID string
	allowCreds := []map[string]any{}

	// If web session exists (e.g., mfa_pending step-up), scope strictly to that session user.
	if u, sess, _, err := s.authenticateWebSessionFull(r); err == nil && u != nil && sess != nil {
		scopedUserID = u.ID
		if creds, cErr := s.store.ListUserWebAuthnCredentials(r.Context(), u.ID); cErr == nil {
			for _, c := range creds {
				entry := map[string]any{"type": "public-key", "id": c.CredentialID}
				if c.Transports != "" {
					entry["transports"] = strings.Split(c.Transports, ",")
				}
				allowCreds = append(allowCreds, entry)
			}
		}
	} else if strings.TrimSpace(req.Identifier) != "" {
		if u, err := s.store.GetUserByIdentifier(r.Context(), req.Identifier); err == nil && u != nil {
			scopedUserID = u.ID
			if creds, cErr := s.store.ListUserWebAuthnCredentials(r.Context(), u.ID); cErr == nil {
				for _, c := range creds {
					entry := map[string]any{"type": "public-key", "id": c.CredentialID}
					if c.Transports != "" {
						entry["transports"] = strings.Split(c.Transports, ",")
					}
					allowCreds = append(allowCreds, entry)
				}
			}
		}
	}

	challenge, err := generateWebAuthnChallenge()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal_error"})
		return
	}
	chalID, err := s.store.CreateWebAuthnChallenge(r.Context(), scopedUserID, "login", challenge, webauthnChallengeTTL, s.now())
	if err != nil {
		s.logger().Error("create webauthn login challenge failed", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal_error"})
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"challenge_id": chalID,
		"publicKey": map[string]any{
			"challenge":        challenge,
			"rpId":             s.webauthnRPID(r),
			"timeout":          300000,
			"userVerification": "preferred",
			"allowCredentials": allowCreds,
		},
	})
}

type passkeyLoginFinishRequest struct {
	ChallengeID string `json:"challenge_id"`
	Credential  struct {
		ID       string `json:"id"`
		RawID    string `json:"rawId"`
		Type     string `json:"type"`
		Response struct {
			ClientDataJSON    string `json:"clientDataJSON"`
			AuthenticatorData string `json:"authenticatorData"`
			Signature         string `json:"signature"`
			UserHandle        string `json:"userHandle"`
		} `json:"response"`
	} `json:"credential"`
}

func (s *Server) handlePasskeyLoginFinish(w http.ResponseWriter, r *http.Request) {
	if !s.checkRateLimit(w, r, s.recoverLimiter) {
		return
	}
	var req passkeyLoginFinishRequest
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_json"})
		return
	}
	now := s.now()
	ch, err := s.store.ConsumeWebAuthnChallenge(r.Context(), req.ChallengeID, "login", now)
	if errors.Is(err, ErrTokenInvalid) {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid_passkey_assertion"})
		return
	}
	if err != nil {
		s.logger().Error("consume login challenge failed", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal_error"})
		return
	}

	credIDKey := strings.TrimRight(firstNonEmpty(req.Credential.ID, req.Credential.RawID), "=")
	cred, err := s.store.GetWebAuthnCredentialByCredID(r.Context(), credIDKey)
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid_passkey_assertion"})
		return
	}
	if ch.UserID != "" && ch.UserID != cred.UserID {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid_passkey_assertion"})
		return
	}

	clientDataRaw, err := decodeBase64URL(req.Credential.Response.ClientDataJSON)
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid_passkey_assertion"})
		return
	}
	authDataRaw, err := decodeBase64URL(req.Credential.Response.AuthenticatorData)
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid_passkey_assertion"})
		return
	}
	sigRaw, err := decodeBase64URL(req.Credential.Response.Signature)
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid_passkey_assertion"})
		return
	}

	_, newSignCount, err := s.verifyClientDataAndRP(clientDataRaw, "webauthn.get", ch.ChallengeB64, authDataRaw)
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid_passkey_assertion"})
		return
	}
	if !verifyCOSEAssertion(cred.Alg, cred.PublicKeyB64, authDataRaw, clientDataRaw, sigRaw) {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid_passkey_assertion"})
		return
	}
	if cred.SignCount > 0 || newSignCount > 0 {
		if newSignCount <= cred.SignCount {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "cloned_authenticator_detected"})
			return
		}
	}
	if err := s.store.UpdateWebAuthnSignCount(r.Context(), cred.ID, newSignCount, now); err != nil {
		s.logger().Error("update webauthn sign count failed", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal_error"})
		return
	}

	u, err := s.store.GetUserByID(r.Context(), cred.UserID)
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid_passkey_assertion"})
		return
	}
	switch u.AccountStatus {
	case "pending_approval":
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "seat_pending_approval"})
		return
	case "pending_setup":
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "seat_setup_required"})
		return
	case "disabled":
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "account_disabled"})
		return
	}

	if existingUser, existingSess, _, sErr := s.authenticateWebSessionFull(r); sErr == nil && existingUser != nil && existingSess != nil && existingUser.ID == u.ID {
		if err := s.store.MarkSessionMFAVerified(r.Context(), existingSess.SessionID, "passkey", now); err != nil {
			s.logger().Error("mark session mfa verified failed", "err", err)
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal_error"})
			return
		}
	} else {
		_ = s.store.EnsureAutoTrial(r.Context(), u.ID, now)
		sessTok, err := s.store.CreateSessionWithMFA(r.Context(), u.ID, "web", webSessionTTL, "passkey", now)
		if err != nil {
			s.logger().Error("create passkey session failed", "err", err)
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal_error"})
			return
		}
		s.setSessionCookie(w, r, sessTok)
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":           true,
		"mfa_verified": true,
	})
}
