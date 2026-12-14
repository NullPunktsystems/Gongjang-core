//go:build windows

package filedialog

import (
	"fmt"
	"runtime"
	"strings"
	"syscall"
	"unsafe"
)

const (
	ofnOverwritePrompt = 0x00000002
	ofnNoChangeDir     = 0x00000008
	ofnPathMustExist   = 0x00000800
	ofnFileMustExist   = 0x00001000
	ofnExplorer        = 0x00080000
	winMaxFileUTF16    = 32768
)

var (
	comdlg32                 = syscall.NewLazyDLL("comdlg32.dll")
	procGetOpenFileNameW     = comdlg32.NewProc("GetOpenFileNameW")
	procGetSaveFileNameW     = comdlg32.NewProc("GetSaveFileNameW")
	procCommDlgExtendedError = comdlg32.NewProc("CommDlgExtendedError")
)

// openFileNameW matches Win32 OPENFILENAMEW from <commdlg.h>.
type openFileNameW struct {
	lStructSize       uint32
	hwndOwner         uintptr
	hInstance         uintptr
	lpstrFilter       *uint16
	lpstrCustomFilter *uint16
	nMaxCustFilter    uint32
	nFilterIndex      uint32
	lpstrFile         *uint16
	nMaxFile          uint32
	lpstrFileTitle    *uint16
	nMaxFileTitle     uint32
	lpstrInitialDir   *uint16
	lpstrTitle        *uint16
	flags             uint32
	nFileOffset       uint16
	nFileExtension    uint16
	lpstrDefExt       *uint16
	lCustData         uintptr
	lpfnHook          uintptr
	lpTemplateName    *uint16
	pvReserved        uintptr
	dwReserved        uint32
	flagsEx           uint32
}

func pickOpenFile(title, filterLabel, pattern string) (string, error) {
	t := strings.TrimSpace(title)
	if t == "" {
		t = "Open File"
	}
	flags := uint32(ofnExplorer | ofnFileMustExist | ofnPathMustExist | ofnNoChangeDir)
	return runWin32Dialog(procGetOpenFileNameW, t, "", filterLabel, pattern, flags)
}

func pickSaveFile(title, defaultName, filterLabel, pattern string) (string, error) {
	t := strings.TrimSpace(title)
	if t == "" {
		t = "Save File"
	}
	flags := uint32(ofnExplorer | ofnOverwritePrompt | ofnPathMustExist | ofnNoChangeDir)
	return runWin32Dialog(procGetSaveFileNameW, t, defaultName, filterLabel, pattern, flags)
}

func runWin32Dialog(proc *syscall.LazyProc, title, defaultName, filterLabel, pattern string, flags uint32) (string, error) {
	if err := proc.Find(); err != nil {
		return "", fmt.Errorf("%w: %v", ErrUnavailable, err)
	}

	fileBuf := make([]uint16, winMaxFileUTF16)
	if name := strings.TrimSpace(defaultName); name != "" {
		if initUTF16, err := syscall.UTF16FromString(stripNUL(name)); err == nil && len(initUTF16) < len(fileBuf) {
			copy(fileBuf, initUTF16)
		}
	}

	filterUTF16 := buildWin32FilterUTF16(filterLabel, pattern)
	titleUTF16, err := syscall.UTF16FromString(stripNUL(title))
	if err != nil {
		return "", fmt.Errorf("filedialog: invalid title: %w", err)
	}

	var defExtUTF16 []uint16
	var defExtPtr *uint16
	if ext := defaultWin32Ext(pattern); ext != "" {
		if encoded, err := syscall.UTF16FromString(ext); err == nil && len(encoded) > 0 {
			defExtUTF16 = encoded
			defExtPtr = &defExtUTF16[0]
		}
	}

	ofn := openFileNameW{
		lStructSize:  uint32(unsafe.Sizeof(openFileNameW{})),
		lpstrFilter:  &filterUTF16[0],
		nFilterIndex: 1,
		lpstrFile:    &fileBuf[0],
		nMaxFile:     uint32(len(fileBuf)),
		lpstrTitle:   &titleUTF16[0],
		flags:        flags,
		lpstrDefExt:  defExtPtr,
	}

	ret, _, _ := proc.Call(uintptr(unsafe.Pointer(&ofn)))
	runtime.KeepAlive(fileBuf)
	runtime.KeepAlive(filterUTF16)
	runtime.KeepAlive(titleUTF16)
	runtime.KeepAlive(defExtUTF16)
	runtime.KeepAlive(&ofn)

	if ret == 0 {
		code, _, _ := procCommDlgExtendedError.Call()
		if code == 0 {
			return "", ErrCanceled
		}
		return "", fmt.Errorf("filedialog: comdlg32 error 0x%x", code)
	}

	chosen := strings.TrimSpace(syscall.UTF16ToString(fileBuf))
	if chosen == "" {
		return "", ErrCanceled
	}
	return chosen, nil
}
