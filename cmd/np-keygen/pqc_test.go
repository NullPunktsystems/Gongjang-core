package main

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
)

func TestNPKeygenHybridPQEndToEnd(t *testing.T) {
	dir := t.TempDir()
	priv := filepath.Join(dir, "master.priv")
	pub := filepath.Join(dir, "master.pub")
	pqPriv := priv + ".mldsa65"
	pqPub := pub + ".mldsa65"
	lic := filepath.Join(dir, "enterprise.nplic")

	var out, errBuf bytes.Buffer
	code := run([]string{"-gen-keys", "-pq", "-out-priv", priv, "-out-pub", pub}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("-gen-keys -pq failed (%d): %s", code, errBuf.String())
	}

	out.Reset()
	errBuf.Reset()
	code = run([]string{"-sign", "-key", priv, "-pq-key", pqPriv, "-tier", "enterprise", "-seats", "5", "-days", "30", "-out", lic}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("-sign -pq-key failed (%d): %s", code, errBuf.String())
	}

	out.Reset()
	errBuf.Reset()
	code = run([]string{"-verify", lic, "-pub", pub, "-pq-pub", pqPub, "-require-pq"}, &out, &errBuf)
	if code != 0 || !strings.Contains(out.String(), "code=OK") {
		t.Fatalf("-verify -pq-pub -require-pq failed (%d): out=%s err=%s", code, out.String(), errBuf.String())
	}
}
