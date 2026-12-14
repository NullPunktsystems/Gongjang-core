package license

import (
	"bytes"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// EnvLicenseVar is the environment variable checked when --license is omitted.
// It accepts inline .nplic JSON, inline Base64/Base64URL-encoded .nplic JSON,
// or a filesystem path to a .nplic file.
const EnvLicenseVar = "NULLPUNKT_LICENSE"

// DefaultLicensePath resolves the canonical user license path
// (~/.config/nullpunkt/license.nplic) using os.UserConfigDir() with a fallback
// to ~/.config when XDG config resolution fails.
func DefaultLicensePath() (string, error) {
	if cfgDir, err := os.UserConfigDir(); err == nil && strings.TrimSpace(cfgDir) != "" {
		return filepath.Join(cfgDir, "nullpunkt", "license.nplic"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		if err == nil {
			err = errors.New("user home directory is empty")
		}
		return "", err
	}
	return filepath.Join(home, ".config", "nullpunkt", "license.nplic"), nil
}

// DefaultLicensePathForApp resolves the canonical license path for an application.
// Standard-bundle apps (or empty appID) use ~/.config/nullpunkt/license.nplic for
// full backwards compatibility; standalone non-bundle apps use an isolated path
// under ~/.config/nullpunkt/licenses/<sanitized-appID>.nplic so multiple standalone
// apps on the same machine never overwrite each other's .nplic.
func DefaultLicensePathForApp(appID string, inStandardBundle bool) (string, error) {
	defPath, err := DefaultLicensePath()
	if err != nil {
		return "", err
	}
	trimmed := strings.TrimSpace(appID)
	if trimmed == "" || inStandardBundle {
		return defPath, nil
	}
	sanitized := sanitizeAppFilename(trimmed)
	if sanitized == "" {
		return "", errors.New("license: invalid app_id for license path")
	}
	return filepath.Join(filepath.Dir(defPath), "licenses", sanitized+".nplic"), nil
}

func sanitizeAppFilename(appID string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(appID)) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '-', r == '_':
			b.WriteRune(r)
		case r == '.':
			b.WriteByte('-')
		}
	}
	out := strings.Trim(b.String(), "-_")
	if out == "" || out == "." || out == ".." {
		return ""
	}
	return out
}

// Discover locates and verifies a Nullpunkt license following strict deterministic
// precedence:
//  1. Explicit --license flagPath (when non-empty)
//  2. NULLPUNKT_LICENSE environment variable (inline JSON, inline Base64, or file path)
//  3. XDG default path (~/.config/nullpunkt/license.nplic)
//
// If no license is configured at the active location, CodeNoLicense is returned
// so callers enter Public Free Evaluation Mode with zero network traffic.
func Discover(flagPath string, opts VerifyOptions) Status {
	if fp := strings.TrimSpace(flagPath); fp != "" {
		return VerifyFile(fp, opts)
	}

	if envRaw := strings.TrimSpace(os.Getenv(EnvLicenseVar)); envRaw != "" {
		return verifyFromEnv(envRaw, opts)
	}

	xdgPath, err := DefaultLicensePath()
	if err != nil {
		return Status{
			Code:    CodeNoLicense,
			Message: "no license configured (evaluation mode)",
		}
	}
	raw, err := os.ReadFile(xdgPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Status{
				Code:    CodeNoLicense,
				Source:  xdgPath,
				Message: "no license file found (evaluation mode)",
			}
		}
		return Status{
			Code:    CodeCorruptFile,
			Source:  xdgPath,
			Message: err.Error(),
		}
	}
	st := VerifyBytes(raw, opts)
	st.Source = xdgPath
	return st
}

func verifyFromEnv(envVal string, opts VerifyOptions) Status {
	trimmed := stripBOMAndSpace([]byte(envVal))
	if len(trimmed) > 0 && trimmed[0] == '{' {
		st := VerifyBytes(trimmed, opts)
		st.Source = "env:" + EnvLicenseVar + ":inline"
		return st
	}

	// If envVal does not point to an existing file on disk, test whether it is
	// an inline Base64 or Base64URL-encoded .nplic JSON envelope.
	if info, statErr := os.Stat(envVal); statErr != nil || info.IsDir() {
		if decoded, ok := tryDecodeBase64JSON(envVal); ok {
			st := VerifyBytes(decoded, opts)
			st.Source = "env:" + EnvLicenseVar + ":base64"
			return st
		}
	}

	st := VerifyFile(envVal, opts)
	st.Source = "env:" + EnvLicenseVar + ":" + envVal
	return st
}

func tryDecodeBase64JSON(s string) ([]byte, bool) {
	compact := strings.Map(func(r rune) rune {
		switch r {
		case ' ', '\t', '\r', '\n':
			return -1
		default:
			return r
		}
	}, s)
	if len(compact) < 16 {
		return nil, false
	}

	encodings := []*base64.Encoding{
		base64.StdEncoding,
		base64.RawStdEncoding,
		base64.URLEncoding,
		base64.RawURLEncoding,
	}
	for _, enc := range encodings {
		raw, err := enc.DecodeString(compact)
		if err != nil {
			continue
		}
		clean := stripBOMAndSpace(raw)
		if len(clean) >= 2 && clean[0] == '{' && clean[len(clean)-1] == '}' && bytes.Contains(clean, []byte(`"kid"`)) {
			return clean, true
		}
	}
	return nil, false
}
