//go:build darwin && cgo

package filedialog

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework Cocoa -framework UniformTypeIdentifiers
#include <stdlib.h>
#include "filedialog_darwin_bridge.h"
*/
import "C"

import (
	"strings"
	"unsafe"
)

const macPathBufSize = 8192

func pickOpenFile(title, filterLabel, pattern string) (string, error) {
	t := strings.TrimSpace(title)
	if t == "" {
		t = "Open File"
	}
	cTitle := C.CString(stripNUL(t))
	defer C.free(unsafe.Pointer(cTitle))

	extsCSV := strings.Join(extractMacExtensions(pattern), ",")
	var cExts *C.char
	if extsCSV != "" {
		cExts = C.CString(extsCSV)
		defer C.free(unsafe.Pointer(cExts))
	}

	buf := make([]C.char, macPathBufSize)
	rc := C.np_mac_open_panel(cTitle, cExts, &buf[0], C.size_t(len(buf)))
	switch int(rc) {
	case 1:
		chosen := strings.TrimSpace(C.GoString(&buf[0]))
		if chosen == "" {
			return "", ErrCanceled
		}
		return chosen, nil
	case 0:
		return "", ErrCanceled
	default:
		return invokeFallbackPicker(Request{
			Mode:        ModeOpen,
			Title:       t,
			FilterLabel: filterLabel,
			Pattern:     pattern,
		})
	}
}

func pickSaveFile(title, defaultName, filterLabel, pattern string) (string, error) {
	t := strings.TrimSpace(title)
	if t == "" {
		t = "Save File"
	}
	cTitle := C.CString(stripNUL(t))
	defer C.free(unsafe.Pointer(cTitle))

	var cDefName *C.char
	if name := strings.TrimSpace(defaultName); name != "" {
		cDefName = C.CString(stripNUL(name))
		defer C.free(unsafe.Pointer(cDefName))
	}

	extsCSV := strings.Join(extractMacExtensions(pattern), ",")
	var cExts *C.char
	if extsCSV != "" {
		cExts = C.CString(extsCSV)
		defer C.free(unsafe.Pointer(cExts))
	}

	buf := make([]C.char, macPathBufSize)
	rc := C.np_mac_save_panel(cTitle, cDefName, cExts, &buf[0], C.size_t(len(buf)))
	switch int(rc) {
	case 1:
		chosen := strings.TrimSpace(C.GoString(&buf[0]))
		if chosen == "" {
			return "", ErrCanceled
		}
		return EnforceSaveExtension(chosen, pattern), nil
	case 0:
		return "", ErrCanceled
	default:
		chosen, err := invokeFallbackPicker(Request{
			Mode:        ModeSave,
			Title:       t,
			DefaultName: defaultName,
			FilterLabel: filterLabel,
			Pattern:     pattern,
		})
		if err != nil {
			return "", err
		}
		return EnforceSaveExtension(chosen, pattern), nil
	}
}
