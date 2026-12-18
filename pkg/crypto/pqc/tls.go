package pqc

import "crypto/tls"

// NewPQTLSConfig returns a server TLS 1.3 configuration preferring the Go
// stdlib hybrid post-quantum key exchange X25519MLKEM768 with X25519 fallback.
func NewPQTLSConfig() *tls.Config {
	return &tls.Config{
		MinVersion: tls.VersionTLS13,
		CurvePreferences: []tls.CurveID{
			tls.X25519MLKEM768,
			tls.X25519,
		},
	}
}

// NewPQTLSClientConfig returns a client TLS 1.3 configuration preferring
// X25519MLKEM768 with X25519 fallback.
func NewPQTLSClientConfig() *tls.Config {
	return &tls.Config{
		MinVersion: tls.VersionTLS13,
		CurvePreferences: []tls.CurveID{
			tls.X25519MLKEM768,
			tls.X25519,
		},
	}
}
