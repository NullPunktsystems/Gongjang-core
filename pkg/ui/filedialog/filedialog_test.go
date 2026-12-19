package filedialog

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"unicode/utf16"
)

func TestResolveOpenDialog_ZenityKDialogAndUnavailable(t *testing.T) {
	t.Parallel()

	zenityLookup := func(name string) (string, error) {
		if name == "zenity" {
			return "/usr/bin/zenity", nil
		}
		return "", errors.New("not found")
	}
	spec, err := resolveOpenDialog(zenityLookup, "Import Airfoil", "Airfoil files (*.dat)", "*.dat")
	if err != nil {
		t.Fatalf("zenity resolve failed: %v", err)
	}
	wantZ := []string{
		"--file-selection",
		"--title=Import Airfoil",
		"--file-filter=Airfoil files (*.dat)|*.dat",
		"--file-filter=All Files (*)|*",
	}
	if spec.bin != "/usr/bin/zenity" || !reflect.DeepEqual(spec.args, wantZ) {
		t.Fatalf("zenity spec = (%q, %v), want (/usr/bin/zenity, %v)", spec.bin, spec.args, wantZ)
	}

	kdialogLookup := func(name string) (string, error) {
		if name == "kdialog" {
			return "/usr/bin/kdialog", nil
		}
		return "", errors.New("not found")
	}
	specK, err := resolveOpenDialog(kdialogLookup, "Import Airfoil", "Airfoil files", "*.dat")
	if err != nil {
		t.Fatalf("kdialog resolve failed: %v", err)
	}
	wantK := []string{"--getopenfilename", ".", "*.dat|Airfoil files\n*|All Files (*)", "--title", "Import Airfoil"}
	if specK.bin != "/usr/bin/kdialog" || !reflect.DeepEqual(specK.args, wantK) {
		t.Fatalf("kdialog spec = (%q, %v), want (/usr/bin/kdialog, %v)", specK.bin, specK.args, wantK)
	}

	noneLookup := func(string) (string, error) { return "", errors.New("not found") }
	if _, err := resolveOpenDialog(noneLookup, "Open", "", ""); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("expected ErrUnavailable, got %v", err)
	}
}

func TestResolveSaveDialog_ZenityKDialogAndUnavailable(t *testing.T) {
	t.Parallel()

	zenityLookup := func(name string) (string, error) {
		if name == "zenity" {
			return "/usr/bin/zenity", nil
		}
		return "", errors.New("not found")
	}
	spec, err := resolveSaveDialog(zenityLookup, "Save Project", "wing.aperture", "Aperture (*.aperture)", "*.aperture")
	if err != nil {
		t.Fatalf("zenity save resolve failed: %v", err)
	}
	wantZ := []string{
		"--file-selection",
		"--save",
		"--confirm-overwrite",
		"--title=Save Project",
		"--filename=wing.aperture",
		"--file-filter=Aperture (*.aperture)|*.aperture",
		"--file-filter=All Files (*)|*",
	}
	if spec.bin != "/usr/bin/zenity" || !reflect.DeepEqual(spec.args, wantZ) {
		t.Fatalf("zenity save spec = (%q, %v), want (/usr/bin/zenity, %v)", spec.bin, spec.args, wantZ)
	}

	kdialogLookup := func(name string) (string, error) {
		if name == "kdialog" {
			return "/usr/bin/kdialog", nil
		}
		return "", errors.New("not found")
	}
	specK, err := resolveSaveDialog(kdialogLookup, "Save Project", "wing.aperture", "Aperture", "*.aperture")
	if err != nil {
		t.Fatalf("kdialog save resolve failed: %v", err)
	}
	wantK := []string{"--getsavefilename", "wing.aperture", "*.aperture|Aperture\n*|All Files (*)", "--title", "Save Project"}
	if specK.bin != "/usr/bin/kdialog" || !reflect.DeepEqual(specK.args, wantK) {
		t.Fatalf("kdialog save spec = (%q, %v), want (/usr/bin/kdialog, %v)", specK.bin, specK.args, wantK)
	}

	noneLookup := func(string) (string, error) { return "", errors.New("not found") }
	if _, err := resolveSaveDialog(noneLookup, "Save", "", "", ""); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("expected ErrUnavailable, got %v", err)
	}
}

func TestBuildWin32FilterUTF16(t *testing.T) {
	t.Parallel()

	decodeNullSeparated := func(buf []uint16) []string {
		if len(buf) < 2 || buf[len(buf)-1] != 0 || buf[len(buf)-2] != 0 {
			t.Fatalf("buffer not double-NUL terminated: %v", buf)
		}
		var out []string
		start := 0
		for i := 0; i < len(buf)-1; i++ {
			if buf[i] == 0 {
				out = append(out, string(utf16.Decode(buf[start:i])))
				start = i + 1
			}
		}
		return out
	}

	got := decodeNullSeparated(buildWin32FilterUTF16("CAD Files (*.step;*.stp)", "*.step *.stp *.step"))
	want := []string{"CAD Files (*.step;*.stp)", "*.step;*.stp", "All Files (*.*)", "*.*"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("win32 filter pairs = %q, want %q", got, want)
	}

	gotDefault := decodeNullSeparated(buildWin32FilterUTF16("", ""))
	wantDefault := []string{"All Files (*.*)", "*.*"}
	if !reflect.DeepEqual(gotDefault, wantDefault) {
		t.Fatalf("win32 default filter pairs = %q, want %q", gotDefault, wantDefault)
	}

	if ext := defaultWin32Ext("*.step *.stp"); ext != "step" {
		t.Fatalf("defaultWin32Ext = %q, want %q", ext, "step")
	}
	if ext := defaultWin32Ext("*.*"); ext != "" {
		t.Fatalf("defaultWin32Ext(*.*) = %q, want empty", ext)
	}
}

func TestMacAppleScriptBuildersAndEscaping(t *testing.T) {
	t.Parallel()

	escaped := escapeAppleScriptString("Open \"foo\"\\bar\n\r\x00baz")
	if escaped != `Open \"foo\"\\barbaz` {
		t.Fatalf("escapeAppleScriptString = %q, want %q", escaped, `Open \"foo\"\\barbaz`)
	}

	exts := extractMacExtensions("*.dat;*.STEP *.stp *.* ../evil")
	wantExts := []string{"dat", "step", "stp"}
	if !reflect.DeepEqual(exts, wantExts) {
		t.Fatalf("extractMacExtensions = %q, want %q", exts, wantExts)
	}

	openScript := buildMacOpenScript(`Import "Airfoil"`, "*.dat *.txt")
	wantOpen := `POSIX path of (choose file with prompt "Import \"Airfoil\"" of type {"dat", "txt"})`
	if openScript != wantOpen {
		t.Fatalf("openScript = %q, want %q", openScript, wantOpen)
	}

	openNoExt := buildMacOpenScript("", "")
	if openNoExt != `POSIX path of (choose file with prompt "Open File")` {
		t.Fatalf("openNoExt = %q", openNoExt)
	}

	saveScript := buildMacSaveScript("Export STEP", `wing "v1".step`)
	wantSave := `POSIX path of (choose file name with prompt "Export STEP" default name "wing \"v1\".step")`
	if saveScript != wantSave {
		t.Fatalf("saveScript = %q, want %q", saveScript, wantSave)
	}

	if strings.Contains(buildMacSaveScript("Title\ndo shell script \"id\"", "a\nb"), "\n") {
		t.Fatalf("newline leaked into AppleScript output")
	}
}

func TestPortalHelpersAndURIDecoding(t *testing.T) {
	t.Parallel()

	if got := portalRequestObjectPath(":1.42", "np_100_1"); got != "/org/freedesktop/portal/desktop/request/1_42/np_100_1" {
		t.Fatalf("portalRequestObjectPath = %q", got)
	}

	specs := buildPortalFilterSpecs("CAD Files", "*.step *.stp")
	if len(specs) != 2 || specs[0].Name != "CAD Files" || len(specs[0].Rules) != 2 || specs[1].Name != "All Files (*)" {
		t.Fatalf("unexpected portal filter specs: %+v", specs)
	}
	if allSpecs := buildPortalFilterSpecs("All", "*"); len(allSpecs) != 1 {
		t.Fatalf("expected 1 filter spec for wildcard pattern, got %+v", allSpecs)
	}

	gotPath, err := parsePortalFileURI("file:///home/user/My%20Wing%20v1.aperture")
	if err != nil || gotPath != "/home/user/My Wing v1.aperture" {
		t.Fatalf("parsePortalFileURI = (%q, %v)", gotPath, err)
	}
	if _, err := parsePortalFileURI("https://example.com/file.step"); err == nil {
		t.Fatalf("expected error for non-file URI scheme")
	}
	if _, err := parsePortalFileURI(""); !errors.Is(err, ErrCanceled) {
		t.Fatalf("expected ErrCanceled for empty URI, got %v", err)
	}
}
