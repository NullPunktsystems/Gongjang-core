package filedialog

import (
	"errors"
	"reflect"
	"testing"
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
	wantZ := []string{"--file-selection", "--title=Import Airfoil", "--file-filter=Airfoil files (*.dat)|*.dat"}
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
	wantK := []string{"--getopenfilename", ".", "*.dat|Airfoil files", "--title", "Import Airfoil"}
	if specK.bin != "/usr/bin/kdialog" || !reflect.DeepEqual(specK.args, wantK) {
		t.Fatalf("kdialog spec = (%q, %v), want (/usr/bin/kdialog, %v)", specK.bin, specK.args, wantK)
	}

	noneLookup := func(string) (string, error) { return "", errors.New("not found") }
	if _, err := resolveOpenDialog(noneLookup, "Open", "", ""); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("expected ErrUnavailable, got %v", err)
	}
}
