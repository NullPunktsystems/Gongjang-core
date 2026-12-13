// Package filedialog provides a lightweight, zero-CGO native file picker
// backed by zenity or kdialog on Linux desktops.
package filedialog

import (
	"errors"
	"fmt"
	"os/exec"
	"strings"
)

// ErrCanceled is returned when the user dismisses the native file dialog.
var ErrCanceled = errors.New("filedialog: selection canceled")

// ErrUnavailable is returned when neither zenity nor kdialog is installed.
var ErrUnavailable = errors.New("filedialog: no native file dialog (zenity or kdialog) available")

// commandSpec describes a resolved external dialog command and its arguments.
type commandSpec struct {
	bin  string
	args []string
}

func formatZenityArgs(title, filterLabel, pattern string) []string {
	t := strings.TrimSpace(title)
	if t == "" {
		t = "Open File"
	}
	args := []string{"--file-selection", "--title=" + t}
	pat := strings.TrimSpace(pattern)
	if pat != "" {
		lbl := strings.TrimSpace(filterLabel)
		if lbl == "" {
			lbl = "Files (" + pat + ")"
		}
		args = append(args, fmt.Sprintf("--file-filter=%s|%s", lbl, pat))
	}
	return args
}

func formatKDialogArgs(title, filterLabel, pattern string) []string {
	args := []string{"--getopenfilename", "."}
	pat := strings.TrimSpace(pattern)
	if pat != "" {
		lbl := strings.TrimSpace(filterLabel)
		if lbl == "" {
			lbl = pat
		}
		args = append(args, fmt.Sprintf("%s|%s", pat, lbl))
	}
	if t := strings.TrimSpace(title); t != "" {
		args = append(args, "--title", t)
	}
	return args
}

func resolveOpenDialog(lookPath func(string) (string, error), title, filterLabel, pattern string) (commandSpec, error) {
	if bin, err := lookPath("zenity"); err == nil && strings.TrimSpace(bin) != "" {
		return commandSpec{bin: bin, args: formatZenityArgs(title, filterLabel, pattern)}, nil
	}
	if bin, err := lookPath("kdialog"); err == nil && strings.TrimSpace(bin) != "" {
		return commandSpec{bin: bin, args: formatKDialogArgs(title, filterLabel, pattern)}, nil
	}
	return commandSpec{}, ErrUnavailable
}

// PickOpenFile opens a native OS file-selection dialog using zenity or kdialog
// and returns the selected file path. Returns ErrCanceled if dismissed or
// ErrUnavailable if no supported dialog binary is found in PATH.
func PickOpenFile(title, filterLabel, pattern string) (string, error) {
	spec, err := resolveOpenDialog(exec.LookPath, title, filterLabel, pattern)
	if err != nil {
		return "", err
	}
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
