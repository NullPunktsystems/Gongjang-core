package license

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const maxInstallLicenseBytes = 64 << 10 // 64 KiB cap for .nplic files

// InstallLicenseBytes strips any UTF-8 BOM/whitespace, accepts either raw
// .nplic JSON or Base64-encoded .nplic JSON, verifies cryptographic integrity
// via VerifyBytes FIRST, and only if valid writes the file atomically (0600)
// to destPath (defaulting to DefaultLicensePath() when destPath is empty).
// Invalid or rejected licenses NEVER modify or overwrite an existing file on disk.
func InstallLicenseBytes(raw []byte, destPath string, opts VerifyOptions) (Status, string, error) {
	candidate := decodeNPLICInput(raw)
	st := VerifyBytes(candidate, opts)
	if !st.Valid || st.Code != CodeOK {
		msg := st.Message
		if msg == "" {
			msg = string(st.Code)
		}
		return st, "", fmt.Errorf("license: install rejected (%s): %s", st.Code, msg)
	}

	resolved := strings.TrimSpace(destPath)
	if resolved == "" {
		defPath, err := DefaultLicensePath()
		if err != nil {
			return st, "", fmt.Errorf("license: resolve default path: %w", err)
		}
		resolved = defPath
	} else {
		exp, err := expandHomePath(resolved)
		if err != nil {
			return st, "", err
		}
		resolved = exp
	}

	formatted := candidate
	if len(formatted) > 0 && formatted[len(formatted)-1] != '\n' {
		formatted = append(bytes.Clone(formatted), '\n')
	}
	if err := writeFileAtomic0600(resolved, formatted); err != nil {
		return st, "", err
	}
	st.Source = resolved
	return st, resolved, nil
}

// InstallLicenseFile reads a .nplic file from srcPath (expanding leading "~/"
// and capping reads at 64 KiB) and installs it via InstallLicenseBytes.
func InstallLicenseFile(srcPath, destPath string, opts VerifyOptions) (Status, string, error) {
	trimmed := strings.TrimSpace(srcPath)
	if trimmed == "" {
		return Status{Code: CodeCorruptFile, Message: "license source path is empty"}, "", errors.New("license: source path must not be empty")
	}
	resolvedSrc, err := expandHomePath(trimmed)
	if err != nil {
		return Status{Code: CodeCorruptFile, Message: err.Error()}, "", err
	}

	f, err := os.Open(resolvedSrc)
	if err != nil {
		code := CodeCorruptFile
		if errors.Is(err, os.ErrNotExist) {
			code = CodeNoLicense
		}
		return Status{Code: code, Source: resolvedSrc, Message: err.Error()}, "", fmt.Errorf("license: open %s: %w", resolvedSrc, err)
	}
	defer f.Close()

	raw, err := io.ReadAll(io.LimitReader(f, maxInstallLicenseBytes+1))
	if err != nil {
		return Status{Code: CodeCorruptFile, Source: resolvedSrc, Message: err.Error()}, "", fmt.Errorf("license: read %s: %w", resolvedSrc, err)
	}
	if len(raw) > maxInstallLicenseBytes {
		return Status{
			Code:    CodeCorruptFile,
			Source:  resolvedSrc,
			Message: fmt.Sprintf("license file exceeds %d byte limit", maxInstallLicenseBytes),
		}, "", fmt.Errorf("license: %s exceeds %d byte limit", resolvedSrc, maxInstallLicenseBytes)
	}

	return InstallLicenseBytes(raw, destPath, opts)
}

// FormatEditionBadge maps any license verification Status to a concise,
// monochrome-safe edition badge label and semantic severity ("neutral", "warn",
// or "critical").
func FormatEditionBadge(st Status) (label string, severity string) {
	switch st.Code {
	case CodeOK:
		if st.Payload != nil {
			switch st.Payload.Tier {
			case TierTrialPro:
				return "TRIAL", "neutral"
			case TierTrialEnt:
				return "ENT TRIAL", "neutral"
			case TierPro:
				if st.PerpetualFallback {
					return "PRO · PERPETUAL", "neutral"
				}
				return "PRO", "neutral"
			case TierEvalEnt:
				return "ENT TRIAL", "neutral"
			case TierEnterprise:
				return "ENTERPRISE", "neutral"
			}
		}
		return "LICENSED", "neutral"
	case CodeNoLicense, "":
		return "EVAL", "neutral"
	case CodeExpired:
		return "LIC EXPIRED", "warn"
	case CodeBuildNewerThanPerpetual:
		return "LIC CUTOFF", "warn"
	case CodeClockBeforeBuild:
		return "LIC CLOCK", "warn"
	case CodeRevoked:
		return "LIC REVOKED", "critical"
	case CodeBadSignature, CodeCorruptFile, CodeKeyScopeViolation:
		return "LIC INVALID", "critical"
	default:
		return "LIC INVALID", "critical"
	}
}

func decodeNPLICInput(raw []byte) []byte {
	clean := stripBOMAndSpace(raw)
	if len(clean) == 0 || clean[0] == '{' {
		return clean
	}
	// Strip embedded whitespace/newlines before attempting Base64 decode.
	compact := make([]byte, 0, len(clean))
	for _, b := range clean {
		if b == ' ' || b == '\t' || b == '\r' || b == '\n' {
			continue
		}
		compact = append(compact, b)
	}
	encodings := []*base64.Encoding{
		base64.StdEncoding,
		base64.RawStdEncoding,
		base64.URLEncoding,
		base64.RawURLEncoding,
	}
	for _, enc := range encodings {
		dec, err := enc.DecodeString(string(compact))
		if err != nil {
			continue
		}
		trimmed := stripBOMAndSpace(dec)
		if len(trimmed) > 0 && trimmed[0] == '{' {
			return trimmed
		}
	}
	return clean
}

func expandHomePath(p string) (string, error) {
	if p == "~" || strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`) {
		home, err := os.UserHomeDir()
		if err != nil || strings.TrimSpace(home) == "" {
			return "", fmt.Errorf("license: resolve home directory: %w", err)
		}
		if p == "~" {
			return home, nil
		}
		return filepath.Join(home, p[2:]), nil
	}
	return p, nil
}
