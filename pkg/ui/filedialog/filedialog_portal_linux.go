//go:build linux || freebsd || openbsd || netbsd

package filedialog

import (
	"fmt"
	"os"
	"strings"
	"sync/atomic"

	"github.com/godbus/dbus/v5"
)

const (
	portalDest      = "org.freedesktop.portal.Desktop"
	portalObjPath   = dbus.ObjectPath("/org/freedesktop/portal/desktop")
	portalChooserIF = "org.freedesktop.portal.FileChooser"
	portalRequestIF = "org.freedesktop.portal.Request"

	envDisablePortal = "NULLPUNKT_FILEDIALOG_DISABLE_PORTAL"
)

var portalTokenSeq atomic.Uint64

func portalDisabledByEnv() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(envDisablePortal))) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

func pickPortalOpenFile(title, filterLabel, pattern string) (string, error) {
	t := strings.TrimSpace(title)
	if t == "" {
		t = "Open File"
	}
	return runPortalFileChooser("OpenFile", t, "", filterLabel, pattern)
}

func pickPortalSaveFile(title, defaultName, filterLabel, pattern string) (string, error) {
	t := strings.TrimSpace(title)
	if t == "" {
		t = "Save File"
	}
	chosen, err := runPortalFileChooser("SaveFile", t, defaultName, filterLabel, pattern)
	if err != nil {
		return "", err
	}
	return EnforceSaveExtension(chosen, pattern), nil
}

func runPortalFileChooser(method, title, defaultName, filterLabel, pattern string) (string, error) {
	if portalDisabledByEnv() {
		return "", ErrUnavailable
	}

	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	defer func() { _ = conn.Close() }()

	names := conn.Names()
	if len(names) == 0 || strings.TrimSpace(names[0]) == "" {
		return "", ErrUnavailable
	}

	token := fmt.Sprintf("np_%d_%d", os.Getpid(), portalTokenSeq.Add(1))
	reqPath := dbus.ObjectPath(portalRequestObjectPath(names[0], token))

	sigCh := make(chan *dbus.Signal, 4)
	conn.Signal(sigCh)
	defer conn.RemoveSignal(sigCh)

	matchOpts := []dbus.MatchOption{
		dbus.WithMatchObjectPath(reqPath),
		dbus.WithMatchInterface(portalRequestIF),
		dbus.WithMatchMember("Response"),
	}
	if err := conn.AddMatchSignal(matchOpts...); err != nil {
		return "", fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	defer func() { _ = conn.RemoveMatchSignal(matchOpts...) }()

	options := map[string]dbus.Variant{
		"handle_token": dbus.MakeVariant(token),
		"modal":        dbus.MakeVariant(true),
	}
	if method == "SaveFile" {
		if name := strings.TrimSpace(defaultName); name != "" {
			options["current_name"] = dbus.MakeVariant(stripNUL(name))
		}
	}
	if filters := buildPortalFilterSpecs(filterLabel, pattern); len(filters) > 0 {
		options["filters"] = dbus.MakeVariant(filters)
		options["current_filter"] = dbus.MakeVariant(filters[0])
	}

	obj := conn.Object(portalDest, portalObjPath)
	var actualPath dbus.ObjectPath
	call := obj.Call(portalChooserIF+"."+method, 0, "", stripNUL(title), options)
	if err := call.Store(&actualPath); err != nil {
		return "", fmt.Errorf("%w: %v", ErrUnavailable, err)
	}

	if actualPath != "" && actualPath != reqPath {
		altMatch := []dbus.MatchOption{
			dbus.WithMatchObjectPath(actualPath),
			dbus.WithMatchInterface(portalRequestIF),
			dbus.WithMatchMember("Response"),
		}
		if addErr := conn.AddMatchSignal(altMatch...); addErr == nil {
			defer func() { _ = conn.RemoveMatchSignal(altMatch...) }()
		}
	}

	for sig := range sigCh {
		if sig == nil {
			break
		}
		if sig.Name != portalRequestIF+".Response" {
			continue
		}
		if sig.Path != reqPath && (actualPath == "" || sig.Path != actualPath) {
			continue
		}
		if len(sig.Body) < 2 {
			return "", ErrCanceled
		}
		code, ok := sig.Body[0].(uint32)
		if !ok {
			return "", ErrCanceled
		}
		if code != 0 {
			return "", ErrCanceled
		}
		results, ok := sig.Body[1].(map[string]dbus.Variant)
		if !ok {
			return "", ErrCanceled
		}
		urisVar, ok := results["uris"]
		if !ok {
			return "", ErrCanceled
		}
		uris, ok := urisVar.Value().([]string)
		if !ok || len(uris) == 0 {
			return "", ErrCanceled
		}
		chosen, parseErr := parsePortalFileURI(uris[0])
		if parseErr != nil {
			return "", parseErr
		}
		return chosen, nil
	}
	return "", ErrCanceled
}
