package client

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	coresrv "github.com/NullPunktsystems/Gongjang-core/pkg/server"
)

func TestEnterpriseClientDisconnected(t *testing.T) {
	var nilCli *EnterpriseClient
	if nilCli.Available() {
		t.Fatal("nil client must not be available")
	}
	if _, err := nilCli.GetProjectGovernance(context.Background(), "p1"); err != ErrNotConnected {
		t.Fatalf("err = %v, want ErrNotConnected", err)
	}
	if err := ValidateCivilianStandard("ASME Y14.5-2018"); err != nil {
		t.Fatalf("civilian standard rejected: %v", err)
	}
	if err := ValidateCivilianStandard("MIL-DTL-31000B"); err == nil {
		t.Fatal("expected disallowed standard error")
	}
}

func TestEnterpriseClientRESTAndLocalSignOff(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/projects/proj1/governance", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(coresrv.ProjectGovernanceConfig{
			ProjectID:     "proj1",
			ProtectedMain: true,
		})
	})
	mux.HandleFunc("/api/v1/projects/proj1/reviews", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"reviews": []coresrv.ReviewRequest{
				{ID: "rev-1", SourceBranch: "feat/a", TargetBranch: "main", Status: coresrv.ReviewStatusOpen},
			},
		})
	})
	ts := httptest.NewServer(mux)
	defer ts.Close()

	base := coresrv.NewClient(ts.URL)
	base.SetHTTPClient(ts.Client())
	cli := NewEnterpriseClient(base, WithHTTPClient(ts.Client()), WithProjectIDResolver(func() string { return "proj1" }))

	if !cli.Available() {
		t.Fatal("expected client to be available")
	}
	gov, err := cli.GetProjectGovernance(context.Background(), "")
	if err != nil || !gov.ProtectedMain {
		t.Fatalf("GetProjectGovernance: gov=%+v err=%v", gov, err)
	}
	revs, err := cli.ListReviews(context.Background(), "", "open")
	if err != nil || len(revs) != 1 || revs[0].ID != "rev-1" {
		t.Fatalf("ListReviews: revs=%+v err=%v", revs, err)
	}

	// Local Ed25519 sign-off roundtrip and tamper detection.
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	dig := ComputeSignOffDigestsFromBytes("proj1", "rev-1", []byte("STEP-DATA"), []byte("TDP-DATA"))
	env, err := SignDesignBundleLocal(priv, coresrv.SignDesignBundleInput{
		ProjectID:  dig.ProjectID,
		Revision:   dig.Revision,
		Standard:   coresrv.DefaultSignOffStandard,
		StepSHA256: dig.StepSHA256,
		TDPSHA256:  dig.TDPSHA256,
		SignerID:   "lead-eng",
		SignerRole: "lead-reviewer",
		AuthMethod: coresrv.SignOffAuthEd25519,
	})
	if err != nil {
		t.Fatalf("SignDesignBundleLocal: %v", err)
	}
	if err := VerifyDesignSignOffLocal(env, dig.StepSHA256, dig.TDPSHA256, pub); err != nil {
		t.Fatalf("VerifyDesignSignOffLocal valid: %v", err)
	}
	if err := VerifyDesignSignOffLocal(env, "deadbeef", dig.TDPSHA256, pub); err == nil {
		t.Fatal("expected tamper verification failure on mismatched STEP SHA")
	}
}

func BenchmarkComputeSignOffDigestsFromBytes(b *testing.B) {
	step := make([]byte, 4096)
	tdp := make([]byte, 4096)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = ComputeSignOffDigestsFromBytes("proj1", "rev1", step, tdp)
	}
}
