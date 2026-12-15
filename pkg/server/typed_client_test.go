package server

import (
	"context"
	"testing"
)

type testDesignDoc struct {
	Name  string  `json:"name"`
	MassK float64 `json:"mass_kg"`
}

type testDesignBundle struct {
	Title string        `json:"title"`
	Doc   testDesignDoc `json:"doc"`
}

func TestTypedClientProjectAndBlindVaultRoundTrip(t *testing.T) {
	ctx := context.Background()
	srv, err := StartIntegrated(ctx)
	if err != nil {
		t.Fatalf("StartIntegrated: %v", err)
	}
	defer func() { _ = srv.Close() }()

	tc := NewTypedClient[testDesignDoc, testDesignBundle](srv.NewIntegratedClient())
	snap, err := tc.CreateProject(ctx, TypedCreateProjectRequest[testDesignDoc]{
		Name:  "Bracket Assembly",
		Model: &testDesignDoc{Name: "Bracket Assembly", MassK: 4.25},
	})
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	if snap.Model == nil || snap.Model.MassK != 4.25 {
		t.Fatalf("unexpected decoded model: %+v", snap.Model)
	}

	got, err := tc.GetProject(ctx, snap.ID)
	if err != nil {
		t.Fatalf("GetProject: %v", err)
	}
	if got.Model == nil || got.Model.Name != "Bracket Assembly" {
		t.Fatalf("GetProject decoded mismatch: %+v", got.Model)
	}

	b := &testDesignBundle{Title: "Rev A", Doc: testDesignDoc{Name: "Bracket Assembly", MassK: 4.25}}
	vs, err := tc.CreateEncryptedVault(ctx, b, "strong-passphrase-123")
	if err != nil {
		t.Fatalf("CreateEncryptedVault: %v", err)
	}
	loaded, rev, err := tc.LoadEncryptedVault(ctx, vs.VaultID, "strong-passphrase-123")
	if err != nil {
		t.Fatalf("LoadEncryptedVault: %v", err)
	}
	if rev != vs.Revision || loaded.Title != "Rev A" || loaded.Doc.MassK != 4.25 {
		t.Fatalf("vault roundtrip mismatch: rev=%d loaded=%+v", rev, loaded)
	}
}
