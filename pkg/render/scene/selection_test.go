package scene

import "testing"

func TestSceneMultiPartSelectionAndFingerprint(t *testing.T) {
	t.Parallel()

	var nilScene *Scene
	if nilScene.IsComponentSelected(1) {
		t.Fatal("nil Scene must not report any component selected")
	}
	if nilScene.SelectedCompsFingerprint() != 0 {
		t.Fatal("nil Scene fingerprint must be 0")
	}

	empty := &Scene{}
	if empty.IsComponentSelected(0) || empty.IsComponentSelected(1) {
		t.Fatal("empty Scene must not report any component selected")
	}
	if empty.SelectedCompsFingerprint() != 0 {
		t.Fatal("empty Scene fingerprint must be 0")
	}

	single := &Scene{SelectedComp: 2}
	if !single.IsComponentSelected(2) || single.IsComponentSelected(1) || single.IsComponentSelected(0) {
		t.Fatalf("single SelectedComp mismatch")
	}
	fpSingle := single.SelectedCompsFingerprint()
	if fpSingle == 0 {
		t.Fatal("non-empty selection must have non-zero fingerprint")
	}

	// Duplicate SelectedComp inside SelectedComps must produce the exact same fingerprint.
	dupSingle := &Scene{
		SelectedComp:  2,
		SelectedComps: map[uint32]bool{2: true, 99: false, 0: true},
	}
	if dupSingle.SelectedCompsFingerprint() != fpSingle {
		t.Fatalf("duplicate SelectedComp fingerprint mismatch: got %d want %d", dupSingle.SelectedCompsFingerprint(), fpSingle)
	}

	// Order-independent multi-selection fingerprint across different map construction orders.
	m1 := &Scene{
		SelectedComp:  1,
		SelectedComps: map[uint32]bool{1: true, 3: true, 1002: true},
	}
	m2 := &Scene{
		SelectedComps: map[uint32]bool{1002: true, 1: true, 3: true},
	}
	for _, id := range []uint32{1, 3, 1002} {
		if !m1.IsComponentSelected(id) || !m2.IsComponentSelected(id) {
			t.Fatalf("expected compID %d selected", id)
		}
	}
	if m1.IsComponentSelected(2) || m2.IsComponentSelected(2) {
		t.Fatal("compID 2 must not be selected")
	}
	if m1.SelectedCompsFingerprint() != m2.SelectedCompsFingerprint() {
		t.Fatalf("multi-select fingerprint must be order-independent: %d vs %d", m1.SelectedCompsFingerprint(), m2.SelectedCompsFingerprint())
	}

	// Adding or removing any component must change the fingerprint.
	m3 := &Scene{
		SelectedComps: map[uint32]bool{1: true, 3: true, 1002: true, 1005: true},
	}
	if m3.SelectedCompsFingerprint() == m1.SelectedCompsFingerprint() {
		t.Fatal("adding component 1005 must change SelectedCompsFingerprint")
	}
}
