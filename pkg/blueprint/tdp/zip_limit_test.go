package tdp

import (
	"bytes"
	"strings"
	"testing"
)

func TestReadBoundedZipEntryRejectsOversizedPayload(t *testing.T) {
	okData, err := readBoundedZipEntry(bytes.NewReader([]byte("hello")), "a.txt", 16)
	if err != nil || string(okData) != "hello" {
		t.Fatalf("expected valid small read, got %q err=%v", string(okData), err)
	}

	oversized := bytes.Repeat([]byte("A"), 32)
	_, err = readBoundedZipEntry(bytes.NewReader(oversized), "bomb.txt", 16)
	if err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Fatalf("expected size limit error for oversized entry, got %v", err)
	}
}
