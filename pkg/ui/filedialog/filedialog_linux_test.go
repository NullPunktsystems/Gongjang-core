//go:build linux || freebsd || openbsd || netbsd

package filedialog

import (
	"errors"
	"testing"
)

func TestLinuxFallbackChain_PortalZenityKDialogGio(t *testing.T) {
	t.Parallel()

	noneLookup := func(string) (string, error) { return "", errors.New("not found") }
	failCmd := func(commandSpec) (string, error) { return "", errors.New("should not run") }
	failFallback := func(Request) (string, error) { return "", errors.New("should not fallback") }

	// 1. Portal succeeds -> short-circuits before zenity/kdialog/Gio.
	got, err := pickLinuxOpenWithBackends(
		func(string, string, string) (string, error) { return "/tmp/from-portal.step", nil },
		noneLookup,
		failCmd,
		failFallback,
		"Open", "STEP", "*.step",
	)
	if err != nil || got != "/tmp/from-portal.step" {
		t.Fatalf("portal primary = (%q, %v)", got, err)
	}

	// 2. Portal cancel -> returns ErrCanceled immediately without falling through.
	_, err = pickLinuxOpenWithBackends(
		func(string, string, string) (string, error) { return "", ErrCanceled },
		func(name string) (string, error) {
			if name == "zenity" {
				return "/usr/bin/zenity", nil
			}
			return "", errors.New("not found")
		},
		failCmd,
		failFallback,
		"Open", "STEP", "*.step",
	)
	if !errors.Is(err, ErrCanceled) {
		t.Fatalf("portal cancel should not fall through, got %v", err)
	}

	// 3. Portal unavailable -> falls back to zenity.
	got, err = pickLinuxOpenWithBackends(
		func(string, string, string) (string, error) { return "", ErrUnavailable },
		func(name string) (string, error) {
			if name == "zenity" {
				return "/usr/bin/zenity", nil
			}
			return "", errors.New("not found")
		},
		func(spec commandSpec) (string, error) {
			if spec.bin != "/usr/bin/zenity" {
				t.Fatalf("expected zenity, got %q", spec.bin)
			}
			return "/tmp/from-zenity.step", nil
		},
		failFallback,
		"Open", "STEP", "*.step",
	)
	if err != nil || got != "/tmp/from-zenity.step" {
		t.Fatalf("zenity fallback = (%q, %v)", got, err)
	}

	// 4. Portal + zenity + kdialog unavailable -> falls back to Gio browser and enforces save extension.
	got, err = pickLinuxSaveWithBackends(
		func(string, string, string, string) (string, error) { return "", ErrUnavailable },
		noneLookup,
		failCmd,
		func(req Request) (string, error) {
			if req.Mode != ModeSave || req.DefaultName != "wing" {
				t.Fatalf("unexpected fallback request: %+v", req)
			}
			return "/tmp/wing", nil
		},
		"Save", "wing", "Aperture", "*.aperture",
	)
	if err != nil || got != "/tmp/wing.aperture" {
		t.Fatalf("gio save fallback = (%q, %v), want (/tmp/wing.aperture, nil)", got, err)
	}
}
