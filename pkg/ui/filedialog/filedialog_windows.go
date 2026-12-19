//go:build windows

package filedialog

import (
	"errors"
	"fmt"
	"runtime"
	"strings"
	"syscall"
	"unsafe"
)

const (
	// Win32 COM constants for IFileOpenDialog / IFileSaveDialog.
	coinitApartmentThreaded = 0x2
	coinitDisableOLE1DDE    = 0x4
	clsctxInprocServer      = 0x1
	rpcEChangedMode         = 0x80010106
	hresultCanceled         = 0x800704C7 // HRESULT_FROM_WIN32(ERROR_CANCELLED)
	sigdnFileSysPath        = 0x80058000

	fosOverwritePrompt = 0x00000002
	fosNoChangeDir     = 0x00000008
	fosForceFileSystem = 0x00000040
	fosPathMustExist   = 0x00000800
	fosFileMustExist   = 0x00001000

	// Legacy comdlg32 fallback flags.
	ofnOverwritePrompt = 0x00000002
	ofnNoChangeDir     = 0x00000008
	ofnPathMustExist   = 0x00000800
	ofnFileMustExist   = 0x00001000
	ofnExplorer        = 0x00080000
	winMaxFileUTF16    = 32768
)

var (
	modOle32             = syscall.NewLazyDLL("ole32.dll")
	procCoInitializeEx   = modOle32.NewProc("CoInitializeEx")
	procCoUninitialize   = modOle32.NewProc("CoUninitialize")
	procCoCreateInstance = modOle32.NewProc("CoCreateInstance")
	procCoTaskMemFree    = modOle32.NewProc("CoTaskMemFree")

	modUser32               = syscall.NewLazyDLL("user32.dll")
	procGetActiveWindow     = modUser32.NewProc("GetActiveWindow")
	procGetForegroundWindow = modUser32.NewProc("GetForegroundWindow")

	comdlg32                 = syscall.NewLazyDLL("comdlg32.dll")
	procGetOpenFileNameW     = comdlg32.NewProc("GetOpenFileNameW")
	procGetSaveFileNameW     = comdlg32.NewProc("GetSaveFileNameW")
	procCommDlgExtendedError = comdlg32.NewProc("CommDlgExtendedError")
)

type comGUID struct {
	Data1 uint32
	Data2 uint16
	Data3 uint16
	Data4 [8]byte
}

var (
	// CLSID_FileOpenDialog {DC1C5A9C-E88A-4dde-A5A1-60F82A20AEF7}
	clsidFileOpenDialog = comGUID{
		Data1: 0xdc1c5a9c,
		Data2: 0xe88a,
		Data3: 0x4dde,
		Data4: [8]byte{0xa5, 0xa1, 0x60, 0xf8, 0x2a, 0x20, 0xae, 0xf7},
	}
	// IID_IFileOpenDialog {d57c7288-d4ad-4768-be02-9d969532d960}
	iidIFileOpenDialog = comGUID{
		Data1: 0xd57c7288,
		Data2: 0xd4ad,
		Data3: 0x4768,
		Data4: [8]byte{0xbe, 0x02, 0x9d, 0x96, 0x95, 0x32, 0xd9, 0x60},
	}
	// CLSID_FileSaveDialog {C0B4E2F3-BA21-4773-8DBA-335EC946EB8B}
	clsidFileSaveDialog = comGUID{
		Data1: 0xc0b4e2f3,
		Data2: 0xba21,
		Data3: 0x4773,
		Data4: [8]byte{0x8d, 0xba, 0x33, 0x5e, 0xc9, 0x46, 0xeb, 0x8b},
	}
	// IID_IFileSaveDialog {84bccd23-5fde-4cdb-aea4-af64b83d78ab}
	iidIFileSaveDialog = comGUID{
		Data1: 0x84bccd23,
		Data2: 0x5fde,
		Data3: 0x4cdb,
		Data4: [8]byte{0xae, 0xa4, 0xaf, 0x64, 0xb8, 0x3d, 0x78, 0xab},
	}
)

type comObject struct {
	vtbl *[32]uintptr
}

func comRelease(ptr **comObject) {
	if ptr == nil || *ptr == nil {
		return
	}
	obj := *ptr
	*ptr = nil
	_, _, _ = syscall.SyscallN(obj.vtbl[2], uintptr(unsafe.Pointer(obj)))
}

type comdlgFilterSpec struct {
	pszName *uint16
	pszSpec *uint16
}

// openFileNameW matches Win32 OPENFILENAMEW from <commdlg.h> for legacy fallback.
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

func activeWindowHWND() uintptr {
	if err := procGetActiveWindow.Find(); err == nil {
		if hwnd, _, _ := procGetActiveWindow.Call(); hwnd != 0 {
			return hwnd
		}
	}
	if err := procGetForegroundWindow.Find(); err == nil {
		if hwnd, _, _ := procGetForegroundWindow.Call(); hwnd != 0 {
			return hwnd
		}
	}
	return 0
}

func utf16PtrToString(p *uint16) string {
	if p == nil {
		return ""
	}
	buf := unsafe.Slice(p, winMaxFileUTF16)
	n := 0
	for n < len(buf) && buf[n] != 0 {
		n++
	}
	return syscall.UTF16ToString(buf[:n])
}

func pickOpenFile(title, filterLabel, pattern string) (string, error) {
	t := strings.TrimSpace(title)
	if t == "" {
		t = "Open File"
	}
	chosen, err := runCOMFileDialog(false, t, "", filterLabel, pattern)
	if err == nil || errors.Is(err, ErrCanceled) {
		return chosen, err
	}
	flags := uint32(ofnExplorer | ofnFileMustExist | ofnPathMustExist | ofnNoChangeDir)
	chosen, err = runWin32Dialog(procGetOpenFileNameW, t, "", filterLabel, pattern, flags)
	if err == nil || errors.Is(err, ErrCanceled) {
		return chosen, err
	}
	return invokeFallbackPicker(Request{
		Mode:        ModeOpen,
		Title:       t,
		FilterLabel: filterLabel,
		Pattern:     pattern,
	})
}

func pickSaveFile(title, defaultName, filterLabel, pattern string) (string, error) {
	t := strings.TrimSpace(title)
	if t == "" {
		t = "Save File"
	}
	chosen, err := runCOMFileDialog(true, t, defaultName, filterLabel, pattern)
	if err == nil {
		return EnforceSaveExtension(chosen, pattern), nil
	}
	if errors.Is(err, ErrCanceled) {
		return "", ErrCanceled
	}
	flags := uint32(ofnExplorer | ofnOverwritePrompt | ofnPathMustExist | ofnNoChangeDir)
	chosen, err = runWin32Dialog(procGetSaveFileNameW, t, defaultName, filterLabel, pattern, flags)
	if err == nil {
		return EnforceSaveExtension(chosen, pattern), nil
	}
	if errors.Is(err, ErrCanceled) {
		return "", ErrCanceled
	}
	chosen, err = invokeFallbackPicker(Request{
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

func buildCOMFilterSpecs(filterLabel, pattern string) ([]comdlgFilterSpec, [][]uint16) {
	var specs []comdlgFilterSpec
	var keep [][]uint16

	addPair := func(name, spec string) {
		nUTF16, err1 := syscall.UTF16FromString(stripNUL(name))
		sUTF16, err2 := syscall.UTF16FromString(stripNUL(spec))
		if err1 != nil || err2 != nil || len(nUTF16) == 0 || len(sUTF16) == 0 {
			return
		}
		keep = append(keep, nUTF16, sUTF16)
		specs = append(specs, comdlgFilterSpec{
			pszName: &nUTF16[0],
			pszSpec: &sUTF16[0],
		})
	}

	pats := parseFilterPatterns(pattern)
	if len(pats) > 0 {
		winPat := strings.Join(pats, ";")
		lbl := strings.TrimSpace(filterLabel)
		if lbl == "" {
			lbl = "Files (" + winPat + ")"
		}
		addPair(lbl, winPat)
	}
	addPair("All Files (*.*)", "*.*")
	return specs, keep
}

func runCOMFileDialog(isSave bool, title, defaultName, filterLabel, pattern string) (string, error) {
	if err := procCoInitializeEx.Find(); err != nil {
		return "", fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	if err := procCoCreateInstance.Find(); err != nil {
		return "", fmt.Errorf("%w: %v", ErrUnavailable, err)
	}

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	hrInit, _, _ := procCoInitializeEx.Call(0, coinitApartmentThreaded|coinitDisableOLE1DDE)
	shouldUninit := false
	switch uint32(hrInit) {
	case 0, 1: // S_OK or S_FALSE
		shouldUninit = true
	case rpcEChangedMode:
		// Thread already initialized in another COM apartment; proceed without uninit.
	default:
		if int32(hrInit) < 0 {
			return "", fmt.Errorf("%w: CoInitializeEx failed (0x%08x)", ErrUnavailable, uint32(hrInit))
		}
	}
	if shouldUninit {
		defer procCoUninitialize.Call()
	}

	clsid := &clsidFileOpenDialog
	iid := &iidIFileOpenDialog
	if isSave {
		clsid = &clsidFileSaveDialog
		iid = &iidIFileSaveDialog
	}

	var dlg *comObject
	hr, _, _ := procCoCreateInstance.Call(
		uintptr(unsafe.Pointer(clsid)),
		0,
		clsctxInprocServer,
		uintptr(unsafe.Pointer(iid)),
		uintptr(unsafe.Pointer(&dlg)),
	)
	if int32(hr) < 0 || dlg == nil {
		return "", fmt.Errorf("%w: CoCreateInstance failed (0x%08x)", ErrUnavailable, uint32(hr))
	}
	defer comRelease(&dlg)

	// Merge existing IFileDialog options with required modal filesystem flags.
	var fos uint32
	_, _, _ = syscall.SyscallN(
		dlg.vtbl[10], // IFileDialog::GetOptions
		uintptr(unsafe.Pointer(dlg)),
		uintptr(unsafe.Pointer(&fos)),
	)
	fos |= fosForceFileSystem | fosPathMustExist | fosNoChangeDir
	if isSave {
		fos |= fosOverwritePrompt
	} else {
		fos |= fosFileMustExist
	}
	_, _, _ = syscall.SyscallN(
		dlg.vtbl[9], // IFileDialog::SetOptions
		uintptr(unsafe.Pointer(dlg)),
		uintptr(fos),
	)

	titleUTF16, err := syscall.UTF16FromString(stripNUL(title))
	if err != nil {
		return "", fmt.Errorf("filedialog: invalid title: %w", err)
	}
	_, _, _ = syscall.SyscallN(
		dlg.vtbl[17], // IFileDialog::SetTitle
		uintptr(unsafe.Pointer(dlg)),
		uintptr(unsafe.Pointer(&titleUTF16[0])),
	)

	specs, keepFilters := buildCOMFilterSpecs(filterLabel, pattern)
	if len(specs) > 0 {
		_, _, _ = syscall.SyscallN(
			dlg.vtbl[4], // IFileDialog::SetFileTypes
			uintptr(unsafe.Pointer(dlg)),
			uintptr(len(specs)),
			uintptr(unsafe.Pointer(&specs[0])),
		)
		_, _, _ = syscall.SyscallN(
			dlg.vtbl[5], // IFileDialog::SetFileTypeIndex (1-based)
			uintptr(unsafe.Pointer(dlg)),
			1,
		)
	}

	var defExtUTF16 []uint16
	if ext := defaultWin32Ext(pattern); ext != "" {
		if encoded, encErr := syscall.UTF16FromString(ext); encErr == nil && len(encoded) > 0 {
			defExtUTF16 = encoded
			_, _, _ = syscall.SyscallN(
				dlg.vtbl[22], // IFileDialog::SetDefaultExtension
				uintptr(unsafe.Pointer(dlg)),
				uintptr(unsafe.Pointer(&defExtUTF16[0])),
			)
		}
	}

	var defNameUTF16 []uint16
	if isSave {
		if name := strings.TrimSpace(defaultName); name != "" {
			if encoded, encErr := syscall.UTF16FromString(stripNUL(name)); encErr == nil && len(encoded) > 0 {
				defNameUTF16 = encoded
				_, _, _ = syscall.SyscallN(
					dlg.vtbl[15], // IFileDialog::SetFileName
					uintptr(unsafe.Pointer(dlg)),
					uintptr(unsafe.Pointer(&defNameUTF16[0])),
				)
			}
		}
	}

	hwnd := activeWindowHWND()
	hrShow, _, _ := syscall.SyscallN(
		dlg.vtbl[3], // IModalWindow::Show
		uintptr(unsafe.Pointer(dlg)),
		hwnd,
	)
	runtime.KeepAlive(titleUTF16)
	runtime.KeepAlive(specs)
	runtime.KeepAlive(keepFilters)
	runtime.KeepAlive(defExtUTF16)
	runtime.KeepAlive(defNameUTF16)

	if uint32(hrShow) == hresultCanceled {
		return "", ErrCanceled
	}
	if int32(hrShow) < 0 {
		return "", fmt.Errorf("filedialog: IFileDialog::Show failed (0x%08x)", uint32(hrShow))
	}

	var item *comObject
	hrRes, _, _ := syscall.SyscallN(
		dlg.vtbl[20], // IFileDialog::GetResult
		uintptr(unsafe.Pointer(dlg)),
		uintptr(unsafe.Pointer(&item)),
	)
	if int32(hrRes) < 0 || item == nil {
		return "", fmt.Errorf("filedialog: IFileDialog::GetResult failed (0x%08x)", uint32(hrRes))
	}
	defer comRelease(&item)

	var pszPath *uint16
	hrName, _, _ := syscall.SyscallN(
		item.vtbl[5], // IShellItem::GetDisplayName
		uintptr(unsafe.Pointer(item)),
		sigdnFileSysPath,
		uintptr(unsafe.Pointer(&pszPath)),
	)
	if int32(hrName) < 0 || pszPath == nil {
		return "", fmt.Errorf("filedialog: IShellItem::GetDisplayName failed (0x%08x)", uint32(hrName))
	}
	defer procCoTaskMemFree.Call(uintptr(unsafe.Pointer(pszPath)))

	chosen := strings.TrimSpace(utf16PtrToString(pszPath))
	if chosen == "" {
		return "", ErrCanceled
	}
	return chosen, nil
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
		hwndOwner:    activeWindowHWND(),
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
