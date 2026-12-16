//go:build darwin

package filedialog

import (
	"errors"
	"fmt"
	"os/exec"
	"strings"
)

func pickOpenFile(title, _ string, pattern string) (string, error) {
	return runAppleScriptDialog(buildMacOpenScript(title, pattern))
}

func pickSaveFile(title, defaultName, _, pattern string) (string, error) {
	chosen, err := runAppleScriptDialog(buildMacSaveScript(title, defaultName))
	if err != nil {
		return "", err
	}
	return EnforceSaveExtension(chosen, pattern), nil
}

func runAppleScriptDialog(script string) (string, error) {
	bin, err := exec.LookPath("osascript")
	if err != nil || strings.TrimSpace(bin) == "" {
		return "", ErrUnavailable
	}
	out, err := exec.Command(bin, "-e", script).Output()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			stderr := string(exitErr.Stderr)
			if strings.Contains(stderr, "-128") || strings.Contains(strings.ToLower(stderr), "user canceled") {
				return "", ErrCanceled
			}
		}
		return "", fmt.Errorf("filedialog: %w", err)
	}
	chosen := strings.TrimSpace(string(out))
	if chosen == "" {
		return "", ErrCanceled
	}
	return chosen, nil
}
