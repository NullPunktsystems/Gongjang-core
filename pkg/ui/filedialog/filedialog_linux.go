//go:build linux || freebsd || openbsd || netbsd

package filedialog

import (
	"errors"
	"fmt"
	"os/exec"
	"strings"
)

func pickOpenFile(title, filterLabel, pattern string) (string, error) {
	return pickLinuxOpenWithBackends(
		pickPortalOpenFile,
		exec.LookPath,
		runDialogCommand,
		invokeFallbackPicker,
		title,
		filterLabel,
		pattern,
	)
}

func pickSaveFile(title, defaultName, filterLabel, pattern string) (string, error) {
	return pickLinuxSaveWithBackends(
		pickPortalSaveFile,
		exec.LookPath,
		runDialogCommand,
		invokeFallbackPicker,
		title,
		defaultName,
		filterLabel,
		pattern,
	)
}

func pickLinuxOpenWithBackends(
	portalFn func(title, filterLabel, pattern string) (string, error),
	lookPath func(string) (string, error),
	runCmd func(commandSpec) (string, error),
	fallbackFn func(Request) (string, error),
	title, filterLabel, pattern string,
) (string, error) {
	if portalFn != nil {
		chosen, err := portalFn(title, filterLabel, pattern)
		if err == nil || errors.Is(err, ErrCanceled) {
			return chosen, err
		}
	}

	spec, err := resolveOpenDialog(lookPath, title, filterLabel, pattern)
	if err == nil {
		chosen, runErr := runCmd(spec)
		if runErr == nil || errors.Is(runErr, ErrCanceled) {
			return chosen, runErr
		}
	} else if !errors.Is(err, ErrUnavailable) {
		return "", err
	}

	return fallbackFn(Request{
		Mode:        ModeOpen,
		Title:       title,
		FilterLabel: filterLabel,
		Pattern:     pattern,
	})
}

func pickLinuxSaveWithBackends(
	portalFn func(title, defaultName, filterLabel, pattern string) (string, error),
	lookPath func(string) (string, error),
	runCmd func(commandSpec) (string, error),
	fallbackFn func(Request) (string, error),
	title, defaultName, filterLabel, pattern string,
) (string, error) {
	if portalFn != nil {
		chosen, err := portalFn(title, defaultName, filterLabel, pattern)
		if err == nil {
			return EnforceSaveExtension(chosen, pattern), nil
		}
		if errors.Is(err, ErrCanceled) {
			return "", ErrCanceled
		}
	}

	spec, err := resolveSaveDialog(lookPath, title, defaultName, filterLabel, pattern)
	if err == nil {
		chosen, runErr := runCmd(spec)
		if runErr == nil {
			return EnforceSaveExtension(chosen, pattern), nil
		}
		if errors.Is(runErr, ErrCanceled) {
			return "", ErrCanceled
		}
	} else if !errors.Is(err, ErrUnavailable) {
		return "", err
	}

	chosen, fbErr := fallbackFn(Request{
		Mode:        ModeSave,
		Title:       title,
		DefaultName: defaultName,
		FilterLabel: filterLabel,
		Pattern:     pattern,
	})
	if fbErr != nil {
		return "", fbErr
	}
	return EnforceSaveExtension(chosen, pattern), nil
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
