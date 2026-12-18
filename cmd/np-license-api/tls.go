package main

import (
	"crypto/tls"
	"net/http"
	"time"

	"github.com/NullPunktsystems/Gongjang-core/pkg/crypto/pqc"
)

func newLicenseAPIHTTPServer(listenAddr string, handler http.Handler) *http.Server {
	return &http.Server{
		Addr:              listenAddr,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    32 << 10,
		TLSConfig:         pqc.NewPQTLSConfig(),
	}
}

func defaultPQTLSConfig() *tls.Config {
	return pqc.NewPQTLSConfig()
}
