package main

import (
	"context"
	"crypto/tls"
	"net/http"
	"path/filepath"
	"slices"
	"testing"
)

func TestLicenseAPIPQTLS13Config(t *testing.T) {
	srv := newLicenseAPIHTTPServer("127.0.0.1:0", http.NewServeMux())
	if srv.TLSConfig == nil {
		t.Fatal("np-license-api TLSConfig must not be nil")
	}
	if srv.TLSConfig.MinVersion != tls.VersionTLS13 {
		t.Fatalf("TLS MinVersion = %#x, want TLS 1.3 (%#x)", srv.TLSConfig.MinVersion, tls.VersionTLS13)
	}
	if !slices.Contains(srv.TLSConfig.CurvePreferences, tls.X25519MLKEM768) {
		t.Fatalf("TLS CurvePreferences %v missing X25519MLKEM768", srv.TLSConfig.CurvePreferences)
	}
}

func TestRevocationChecksFailClosed(t *testing.T) {
	store, err := OpenStore(filepath.Join(t.TempDir(), "rev.db"))
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	defer store.Close()

	// Missing row (e.g. deleted org CASCADE) must fail closed (revoked == true).
	if !store.IsCITokenRevoked(context.Background(), "cit_missing") {
		t.Fatal("SEC-CORE-002: IsCITokenRevoked must fail closed on missing row")
	}
	if !store.IsDelegatedCertRevoked(context.Background(), "dcert_missing") {
		t.Fatal("SEC-CORE-002: IsDelegatedCertRevoked must fail closed on missing row")
	}

	// Canceled context must fail closed.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if !store.IsCITokenRevoked(ctx, "cit_any") {
		t.Fatal("SEC-CORE-002: IsCITokenRevoked must fail closed on canceled context")
	}
	if !store.IsDelegatedCertRevoked(ctx, "dcert_any") {
		t.Fatal("SEC-CORE-002: IsDelegatedCertRevoked must fail closed on canceled context")
	}
}
