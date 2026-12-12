package license

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	maxRefreshResponseBytes = 1 << 20 // 1 MiB bounded read
	defaultRefreshTimeout   = 15 * time.Second
)

// ManagementURLs contains optional hosted billing management links returned by
// POST /api/v1/license/refresh.
type ManagementURLs struct {
	UpdatePaymentMethod string `json:"update_payment_method,omitempty"`
	Cancel              string `json:"cancel,omitempty"`
}

// RefreshResult reports the verified .nplic artifact and subscription metadata
// written atomically by an explicit user-triggered RefreshFromAPI call.
type RefreshResult struct {
	RawLicense            []byte         `json:"-"`
	LicenseNPLIC          string         `json:"license_nplic"`
	Status                Status         `json:"verification"`
	DestPath              string         `json:"dest_path"`
	PaidMonthsTotal       int            `json:"paid_months_total"`
	Tier                  string         `json:"tier"`
	SubscriptionStatus    string         `json:"status"`
	ValidUntil            string         `json:"valid_until"`
	PerpetualMaxBuildDate *string        `json:"perpetual_max_build_date,omitempty"`
	ManagementURLs        ManagementURLs `json:"management_urls,omitempty"`
}

type refreshAPIEnvelope struct {
	LicenseNPLIC          json.RawMessage `json:"license_nplic"`
	PaidMonthsTotal       int             `json:"paid_months_total"`
	Tier                  string          `json:"tier"`
	Status                string          `json:"status"`
	ValidUntil            string          `json:"valid_until"`
	PerpetualMaxBuildDate *string         `json:"perpetual_max_build_date"`
	ManagementURLs        ManagementURLs  `json:"management_urls"`
	Error                 string          `json:"error"`
}

// RefreshFromAPI performs a single explicit POST /api/v1/license/refresh request
// authenticated with Authorization: Bearer <token>, cryptographically verifies
// the returned .nplic bytes BEFORE touching disk, and atomically writes the
// verified license file (0600 permissions + fsync + rename) to destPath.
//
// No background goroutines, timers, or automatic retries are spawned.
func RefreshFromAPI(
	ctx context.Context,
	client *http.Client,
	apiBaseURL, token, destPath string,
	opts VerifyOptions,
) (*RefreshResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}

	token = strings.TrimSpace(token)
	if token == "" {
		return nil, errors.New("license: refresh token must not be empty")
	}
	if strings.ContainsAny(token, "\r\n ") {
		return nil, errors.New("license: refresh token contains invalid whitespace characters")
	}

	endpoint, err := buildRefreshEndpoint(apiBaseURL)
	if err != nil {
		return nil, err
	}

	destPath = strings.TrimSpace(destPath)
	if destPath == "" {
		destPath, err = DefaultLicensePath()
		if err != nil {
			return nil, fmt.Errorf("license: resolve destination path: %w", err)
		}
	}

	if client == nil {
		client = &http.Client{Timeout: defaultRefreshTimeout}
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, http.NoBody)
	if err != nil {
		return nil, fmt.Errorf("license: build refresh request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("license: refresh request failed: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxRefreshResponseBytes+1))
	if err != nil {
		return nil, fmt.Errorf("license: read refresh response: %w", err)
	}
	if len(body) > maxRefreshResponseBytes {
		return nil, errors.New("license: refresh response exceeds 1 MiB limit")
	}

	if resp.StatusCode != http.StatusOK {
		var errEnv struct {
			Error   string `json:"error"`
			Message string `json:"message"`
		}
		_ = json.Unmarshal(body, &errEnv)
		detail := strings.TrimSpace(errEnv.Error)
		if detail == "" {
			detail = strings.TrimSpace(errEnv.Message)
		}
		if detail == "" {
			detail = strings.TrimSpace(string(body))
		}
		if detail != "" {
			return nil, fmt.Errorf("license: refresh failed with HTTP %d: %s", resp.StatusCode, detail)
		}
		return nil, fmt.Errorf("license: refresh failed with HTTP %d", resp.StatusCode)
	}

	rawNPLIC, env, err := extractRefreshedLicense(body)
	if err != nil {
		return nil, err
	}

	st := VerifyBytes(rawNPLIC, opts)
	if !st.Valid || st.Code != CodeOK {
		return nil, fmt.Errorf("license: refreshed .nplic failed verification (%s): %s", st.Code, st.Message)
	}

	formatted := rawNPLIC
	if len(formatted) > 0 && formatted[len(formatted)-1] != '\n' {
		formatted = append(bytes.Clone(formatted), '\n')
	}
	if err := writeFileAtomic0600(destPath, formatted); err != nil {
		return nil, err
	}
	st.Source = destPath

	res := &RefreshResult{
		RawLicense:            formatted,
		LicenseNPLIC:          string(bytes.TrimSpace(formatted)),
		Status:                st,
		DestPath:              destPath,
		PaidMonthsTotal:       env.PaidMonthsTotal,
		Tier:                  env.Tier,
		SubscriptionStatus:    env.Status,
		ValidUntil:            env.ValidUntil,
		PerpetualMaxBuildDate: env.PerpetualMaxBuildDate,
		ManagementURLs:        env.ManagementURLs,
	}
	if res.Tier == "" && st.Payload != nil {
		res.Tier = st.Payload.Tier
	}
	if res.ValidUntil == "" && st.Payload != nil {
		res.ValidUntil = st.Payload.ValidUntil
	}
	if res.PerpetualMaxBuildDate == nil && st.Payload != nil && st.Payload.PerpetualMaxBuildDate != nil {
		s := *st.Payload.PerpetualMaxBuildDate
		res.PerpetualMaxBuildDate = &s
	}
	return res, nil
}

func buildRefreshEndpoint(apiBaseURL string) (string, error) {
	base := strings.TrimSpace(apiBaseURL)
	if base == "" {
		return "", errors.New("license: apiBaseURL must not be empty")
	}
	u, err := url.Parse(base)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", fmt.Errorf("license: invalid apiBaseURL %q", apiBaseURL)
	}
	u.Path = strings.TrimRight(u.Path, "/") + "/api/v1/license/refresh"
	u.RawQuery = ""
	u.Fragment = ""
	return u.String(), nil
}

func extractRefreshedLicense(body []byte) ([]byte, refreshAPIEnvelope, error) {
	var env refreshAPIEnvelope
	clean := stripBOMAndSpace(body)
	if len(clean) == 0 {
		return nil, env, errors.New("license: empty refresh response body")
	}
	if err := json.Unmarshal(clean, &env); err != nil {
		return nil, env, fmt.Errorf("license: decode refresh response JSON: %w", err)
	}

	rawField := bytes.TrimSpace(env.LicenseNPLIC)
	if len(rawField) > 0 && !bytes.Equal(rawField, []byte("null")) {
		if rawField[0] == '"' {
			var s string
			if err := json.Unmarshal(rawField, &s); err != nil {
				return nil, env, fmt.Errorf("license: decode license_nplic string: %w", err)
			}
			return []byte(s), env, nil
		}
		if rawField[0] == '{' {
			return bytes.Clone(rawField), env, nil
		}
		return nil, env, errors.New("license: unexpected license_nplic field format")
	}

	// Fallback: accept a direct raw File JSON envelope if returned un-nested.
	var direct File
	if err := json.Unmarshal(clean, &direct); err == nil && direct.KID != "" && direct.PayloadB64 != "" && direct.SigB64 != "" {
		return bytes.Clone(clean), env, nil
	}

	if msg := strings.TrimSpace(env.Error); msg != "" {
		return nil, env, fmt.Errorf("license: refresh response error: %s", msg)
	}
	return nil, env, errors.New("license: refresh response missing license_nplic")
}

func writeFileAtomic0600(destPath string, data []byte) error {
	dir := filepath.Dir(destPath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("license: create license directory %s: %w", dir, err)
	}

	tmp, err := os.CreateTemp(dir, ".license-*.nplic.tmp")
	if err != nil {
		return fmt.Errorf("license: create temp license file: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()

	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("license: chmod 0600 temp file: %w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("license: write temp license file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("license: fsync temp license file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("license: close temp license file: %w", err)
	}
	if err := os.Rename(tmpName, destPath); err != nil {
		return fmt.Errorf("license: atomic rename to %s: %w", destPath, err)
	}
	cleanup = false
	return nil
}
