package license

import (
	"crypto/sha256"
	"encoding/hex"
	"testing"
)

func TestDefaultOnlineProKeyMatchesLiveThinkboxFingerprint(t *testing.T) {
	t.Parallel()
	kr := DefaultKeyring()
	entry, ok := kr[DefaultOnlineProKID]
	if !ok {
		t.Fatalf("missing %s in DefaultKeyring", DefaultOnlineProKID)
	}
	if entry.KeyClass != KeyClassOnlinePro {
		t.Fatalf("unexpected key class %q", entry.KeyClass)
	}
	gotHex := hex.EncodeToString(entry.PubKey)
	const wantHex = "ea12dcda662f2b9be37a8972b6e48da9205f63ca29c48a27eb3dce435a4ec6fd"
	if gotHex != wantHex {
		t.Fatalf("pro-online-2026-v1 pubkey hex = %s, want %s", gotHex, wantHex)
	}
	sum := sha256.Sum256(entry.PubKey)
	gotSHA := hex.EncodeToString(sum[:])
	const wantSHA = "2f5f7c19e48c3348c220388cff0e6b9af0061605d8c7303c31a584dc1e5c2b31"
	if gotSHA != wantSHA {
		t.Fatalf("pro-online-2026-v1 sha256 = %s, want %s", gotSHA, wantSHA)
	}
}
