package sovereign

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sync"
	"time"
)

const genesisHash = "0000000000000000000000000000000000000000000000000000000000000000"

// AuditEntry is one immutable link in the hash chain.
type AuditEntry struct {
	Seq       uint64    `json:"seq"`
	Timestamp time.Time `json:"timestamp"`
	UserID    string    `json:"user_id"`
	Action    string    `json:"action"`
	Resource  string    `json:"resource"`
	Allowed   bool      `json:"allowed"`
	Reason    string    `json:"reason"`
	PrevHash  string    `json:"prev_hash"`
	Hash      string    `json:"hash"`
}

// AuditLedger is a concurrency-safe SHA-256 hash chain that detects any
// post-hoc modification, reordering, or deletion of entries.
type AuditLedger struct {
	mu      sync.RWMutex
	entries []AuditEntry
}

// NewAuditLedger creates an empty ledger.
func NewAuditLedger() *AuditLedger {
	return &AuditLedger{}
}

// Append records an event chained to the previous entry's hash.
func (l *AuditLedger) Append(userID, action, resource string, allowed bool, reason string) AuditEntry {
	l.mu.Lock()
	defer l.mu.Unlock()
	prev := genesisHash
	if n := len(l.entries); n > 0 {
		prev = l.entries[n-1].Hash
	}
	e := AuditEntry{
		Seq:       uint64(len(l.entries) + 1),
		Timestamp: time.Now().UTC(),
		UserID:    userID,
		Action:    action,
		Resource:  resource,
		Allowed:   allowed,
		Reason:    reason,
		PrevHash:  prev,
	}
	e.Hash = computeEntryHash(e)
	l.entries = append(l.entries, e)
	return e
}

// Record evaluates sub against res with EvaluateABAC and appends the verdict.
func (l *AuditLedger) Record(sub Subject, action string, res Resource) ABACDecision {
	d := EvaluateABAC(sub, res)
	l.Append(sub.UserID, action, res.ID, d.Allowed, d.Reason)
	return d
}

// Entries returns a snapshot copy of all entries.
func (l *AuditLedger) Entries() []AuditEntry {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return append([]AuditEntry(nil), l.entries...)
}

// Len returns the number of entries.
func (l *AuditLedger) Len() int {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return len(l.entries)
}

// Verify checks the ledger's own chain.
func (l *AuditLedger) Verify() error {
	return VerifyChain(l.Entries())
}

// MarshalJSON encodes the entries as a JSON array.
func (l *AuditLedger) MarshalJSON() ([]byte, error) {
	return json.Marshal(l.Entries())
}

// UnmarshalJSON loads entries and rejects any chain that fails verification.
func (l *AuditLedger) UnmarshalJSON(data []byte) error {
	var entries []AuditEntry
	if err := json.Unmarshal(data, &entries); err != nil {
		return fmt.Errorf("sovereign: unmarshal audit ledger: %w", err)
	}
	if err := VerifyChain(entries); err != nil {
		return err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.entries = entries
	return nil
}

// VerifyChain validates sequence numbers, hash links, and entry hashes.
func VerifyChain(entries []AuditEntry) error {
	prev := genesisHash
	for i, e := range entries {
		if e.Seq != uint64(i+1) {
			return fmt.Errorf("sovereign: audit sequence gap at index %d (got seq %d)", i, e.Seq)
		}
		if e.PrevHash != prev {
			return fmt.Errorf("sovereign: broken hash link at seq %d", e.Seq)
		}
		if e.Hash != computeEntryHash(e) {
			return fmt.Errorf("sovereign: audit tamper detected at seq %d", e.Seq)
		}
		prev = e.Hash
	}
	return nil
}

func computeEntryHash(e AuditEntry) string {
	e.Hash = ""
	raw, _ := json.Marshal(e)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}
