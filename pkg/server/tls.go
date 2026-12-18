package server

import (
	"crypto/tls"
	"net/http"

	"github.com/NullPunktsystems/Gongjang-core/pkg/crypto/pqc"
)

// NewPQTLSConfig returns the server TLS 1.3 configuration preferring X25519MLKEM768.
func NewPQTLSConfig() *tls.Config {
	return pqc.NewPQTLSConfig()
}

// NewPQTLSClientConfig returns the client TLS 1.3 configuration preferring X25519MLKEM768.
func NewPQTLSClientConfig() *tls.Config {
	return pqc.NewPQTLSClientConfig()
}

func newPQHTTPTransport() *http.Transport {
	if dt, ok := http.DefaultTransport.(*http.Transport); ok && dt != nil {
		tr := dt.Clone()
		tr.TLSClientConfig = NewPQTLSClientConfig()
		return tr
	}
	return &http.Transport{
		TLSClientConfig: NewPQTLSClientConfig(),
	}
}
