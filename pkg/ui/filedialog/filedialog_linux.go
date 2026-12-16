//go:build linux || freebsd || openbsd || netbsd

package filedialog

import (
	"errors"
	"fmt"
	"os/exec"
	"strings"
)

func pickOpenFile(title, filterLabel, pattern string) (string, error) {
	spec, err := resolveOpenDialog(exec.LookPath, title, filterLabel, pattern)
	if err != nil {
		if errors.Is(err, ErrUnavailable) {
			return invokeFallbackPicker(Request{
				Mode:        ModeOpen,
				Title:       title,
				FilterLabel: filterLabel,
				Pattern:     pattern,
			})
		}
		return "", err
	}
	return runDialogCommand(spec)
}

func pickSaveFile(title, defaultName, filterLabel, pattern string) (string, error) {
	spec, err := resolveSaveDialog(exec.LookPath, title, defaultName, filterLabel, pattern)
	if err != nil {
		if errors.Is(err, ErrUnavailable) {
			return invokeFallbackPicker(Request{
				Mode:        ModeSave,
				Title:       title,
				DefaultName: defaultName,
				FilterLabel: filterLabel,
				Pattern:     pattern,
			})
		}
		return "", err
	}
	return runDialogCommand(spec)
}

func runDialogCommand(spec commandSpec) (string, error) {
	out, err := exec.Command(spec.bin, spec.args...).Output()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 {
			return "", ErrCanceled
		}
		return "", fmt.Errorf("filedialog: %w", err)
	}
	chosen := strings.TrimSpace(string(out))
	if chosen == "" {
		return "", ErrCanceled
	}
	return chosen, nil
}
