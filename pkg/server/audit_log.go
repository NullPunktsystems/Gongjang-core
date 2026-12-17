package server

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// AuditExportSchema identifies deterministic JSON audit exports.
	AuditExportSchema = "nullpunkt.audit_export.v1"
	auditGenesisHash  = "0000000000000000000000000000000000000000000000000000000000000000"
)

// AuditEvent is a tamper-evident hash-chained governance and security event.
type AuditEvent struct {
	Seq         int64             `json:"seq"`
	EventID     string            `json:"event_id"`
	Timestamp   string            `json:"timestamp"`
	ActorID     string            `json:"actor_id"`
	ActorRole   string            `json:"actor_role"`
	Action      string            `json:"action"`
	ProjectID   string            `json:"project_id,omitempty"`
	Target      string            `json:"target,omitempty"`
	Outcome     string            `json:"outcome"` // "allow", "deny", "error"
	Details     map[string]string `json:"details,omitempty"`
	DetailsJSON string            `json:"details_json"`
	PrevHash    string            `json:"prev_hash"`
	Hash        string            `json:"hash"`
}

// AuditExportEnvelope is returned by JSON audit log exports.
type AuditExportEnvelope struct {
	Schema     string       `json:"schema"`
	ExportedAt string       `json:"exported_at"`
	ChainValid bool         `json:"chain_valid"`
	HeadHash   string       `json:"head_hash"`
	Count      int          `json:"count"`
	Events     []AuditEvent `json:"events"`
}

// AuditLog maintains an append-only, hash-chained audit ledger with optional JSONL persistence.
type AuditLog struct {
	mu       sync.RWMutex
	events   []AuditEvent
	headHash string
	path     string
	nowFn    func() time.Time
}

// NewAuditLog creates or loads an append-only hash-chained AuditLog.
func NewAuditLog(persistPath string, nowFn func() time.Time) (*AuditLog, error) {
	if nowFn == nil {
		nowFn = func() time.Time { return time.Now().UTC() }
	}
	al := &AuditLog{
		headHash: auditGenesisHash,
		path:     strings.TrimSpace(persistPath),
		nowFn:    nowFn,
	}
	if al.path != "" {
		if err := al.loadFromDisk(); err != nil {
			return nil, err
		}
	}
	return al, nil
}

func (a *AuditLog) loadFromDisk() error {
	f, err := os.Open(a.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("audit: open %s: %w", a.path, err)
	}
	defer func() { _ = f.Close() }()

	var loaded []AuditEvent
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 64<<10), 2<<20)
	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		var ev AuditEvent
		if err := json.Unmarshal(line, &ev); err != nil {
			return fmt.Errorf("audit: parse persisted event: %w", err)
		}
		loaded = append(loaded, ev)
	}
	if err := scanner.Err(); err != nil {
		return fmt.Errorf("audit: read %s: %w", a.path, err)
	}
	if err := VerifyAuditChain(loaded); err != nil {
		return fmt.Errorf("audit: persisted chain tampered: %w", err)
	}
	a.events = loaded
	if len(loaded) > 0 {
		a.headHash = loaded[len(loaded)-1].Hash
	}
	return nil
}

func canonicalDetailsJSON(details map[string]string) (map[string]string, string) {
	if len(details) == 0 {
		return nil, "{}"
	}
	keys := make([]string, 0, len(details))
	cloned := make(map[string]string, len(details))
	for k, v := range details {
		k = strings.TrimSpace(k)
		if k == "" {
			continue
		}
		cloned[k] = v
		keys = append(keys, k)
	}
	if len(keys) == 0 {
		return nil, "{}"
	}
	sort.Strings(keys)
	var b strings.Builder
	b.WriteByte('{')
	for i, k := range keys {
		if i > 0 {
			b.WriteByte(',')
		}
		kb, _ := json.Marshal(k)
		vb, _ := json.Marshal(cloned[k])
		b.Write(kb)
		b.WriteByte(':')
		b.Write(vb)
	}
	b.WriteByte('}')
	return cloned, b.String()
}

func computeAuditEventHash(ev AuditEvent) string {
	var b strings.Builder
	b.WriteString("nullpunkt.audit.v1\n")
	b.WriteString(strconv.FormatInt(ev.Seq, 10))
	b.WriteByte('\n')
	b.WriteString(ev.EventID)
	b.WriteByte('\n')
	b.WriteString(ev.Timestamp)
	b.WriteByte('\n')
	b.WriteString(ev.ActorID)
	b.WriteByte('\n')
	b.WriteString(ev.ActorRole)
	b.WriteByte('\n')
	b.WriteString(ev.Action)
	b.WriteByte('\n')
	b.WriteString(ev.ProjectID)
	b.WriteByte('\n')
	b.WriteString(ev.Target)
	b.WriteByte('\n')
	b.WriteString(ev.Outcome)
	b.WriteByte('\n')
	b.WriteString(ev.DetailsJSON)
	b.WriteByte('\n')
	b.WriteString(ev.PrevHash)
	b.WriteByte('\n')
	sum := sha256.Sum256([]byte(b.String()))
	return hex.EncodeToString(sum[:])
}

// VerifyAuditChain validates every hash link and sequence number in an exported audit event slice.
func VerifyAuditChain(events []AuditEvent) error {
	prev := auditGenesisHash
	for i, ev := range events {
		expectedSeq := int64(i + 1)
		if ev.Seq != expectedSeq {
			return fmt.Errorf("audit chain sequence gap at index %d: got seq %d, want %d", i, ev.Seq, expectedSeq)
		}
		if ev.PrevHash != prev {
			return fmt.Errorf("audit chain prev_hash mismatch at seq %d: got %s, want %s", ev.Seq, ev.PrevHash, prev)
		}
		detailsJSON := ev.DetailsJSON
		if detailsJSON == "" {
			_, detailsJSON = canonicalDetailsJSON(ev.Details)
		}
		checkEv := ev
		checkEv.DetailsJSON = detailsJSON
		want := computeAuditEventHash(checkEv)
		if ev.Hash != want {
			return fmt.Errorf("audit chain hash mismatch at seq %d: got %s, want %s", ev.Seq, ev.Hash, want)
		}
		prev = ev.Hash
	}
	return nil
}

// Append records a new hash-chained event and persists it when configured.
func (a *AuditLog) Append(actorID, actorRole, action, projectID, target, outcome string, details map[string]string) AuditEvent {
	a.mu.Lock()
	defer a.mu.Unlock()

	seq := int64(len(a.events) + 1)
	ts := a.nowFn().UTC().Format(time.RFC3339Nano)
	cleanDetails, detailsJSON := canonicalDetailsJSON(details)
	evID := fmt.Sprintf("aud_%08d", seq)
	ev := AuditEvent{
		Seq:         seq,
		EventID:     evID,
		Timestamp:   ts,
		ActorID:     strings.TrimSpace(actorID),
		ActorRole:   strings.TrimSpace(actorRole),
		Action:      strings.TrimSpace(action),
		ProjectID:   strings.TrimSpace(projectID),
		Target:      strings.TrimSpace(target),
		Outcome:     strings.TrimSpace(outcome),
		Details:     cleanDetails,
		DetailsJSON: detailsJSON,
		PrevHash:    a.headHash,
	}
	ev.Hash = computeAuditEventHash(ev)
	a.events = append(a.events, ev)
	a.headHash = ev.Hash

	if a.path != "" {
		if err := os.MkdirAll(filepath.Dir(a.path), 0o750); err == nil {
			if raw, mErr := json.Marshal(ev); mErr == nil {
				if fh, oErr := os.OpenFile(a.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600); oErr == nil {
					_, _ = fh.Write(append(raw, '\n'))
					_ = fh.Close()
				}
			}
		}
	}
	return cloneAuditEvent(ev)
}

func cloneAuditEvent(ev AuditEvent) AuditEvent {
	out := ev
	if len(ev.Details) > 0 {
		out.Details = make(map[string]string, len(ev.Details))
		for k, v := range ev.Details {
			out.Details[k] = v
		}
	}
	return out
}

// Snapshot returns a copy of all recorded events and the current chain head hash.
func (a *AuditLog) Snapshot(projectFilter string) ([]AuditEvent, string, bool) {
	a.mu.RLock()
	defer a.mu.RUnlock()

	chainOK := VerifyAuditChain(a.events) == nil
	filter := strings.TrimSpace(projectFilter)
	out := make([]AuditEvent, 0, len(a.events))
	for _, ev := range a.events {
		if filter != "" && ev.ProjectID != filter {
			continue
		}
		out = append(out, cloneAuditEvent(ev))
	}
	return out, a.headHash, chainOK
}

// ExportJSON formats the audit log as deterministic JSON bytes.
func (a *AuditLog) ExportJSON(projectFilter string) ([]byte, error) {
	events, head, valid := a.Snapshot(projectFilter)
	env := AuditExportEnvelope{
		Schema:     AuditExportSchema,
		ExportedAt: a.nowFn().UTC().Format(time.RFC3339),
		ChainValid: valid,
		HeadHash:   head,
		Count:      len(events),
		Events:     events,
	}
	return json.Marshal(env)
}

// sanitizeCSVCell guards free-text cells against spreadsheet formula injection.
func sanitizeCSVCell(s string) string {
	if s == "" {
		return ""
	}
	switch s[0] {
	case '=', '+', '-', '@', '\t', '\r':
		return "'" + s
	default:
		return s
	}
}

// ExportCSV formats the audit log as deterministic RFC 4180 CSV bytes.
func (a *AuditLog) ExportCSV(projectFilter string) ([]byte, error) {
	events, _, _ := a.Snapshot(projectFilter)
	var buf bytes.Buffer
	cw := csv.NewWriter(&buf)
	header := []string{
		"seq", "event_id", "timestamp", "actor_id", "actor_role",
		"action", "project_id", "target", "outcome", "details_json",
		"prev_hash", "hash",
	}
	if err := cw.Write(header); err != nil {
		return nil, err
	}
	for _, ev := range events {
		row := []string{
			strconv.FormatInt(ev.Seq, 10),
			ev.EventID,
			ev.Timestamp,
			sanitizeCSVCell(ev.ActorID),
			sanitizeCSVCell(ev.ActorRole),
			sanitizeCSVCell(ev.Action),
			sanitizeCSVCell(ev.ProjectID),
			sanitizeCSVCell(ev.Target),
			sanitizeCSVCell(ev.Outcome),
			ev.DetailsJSON,
			ev.PrevHash,
			ev.Hash,
		}
		if err := cw.Write(row); err != nil {
			return nil, err
		}
	}
	cw.Flush()
	if err := cw.Error(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (s *Server) recordAudit(u User, action, projectID, target, outcome string, details map[string]string) {
	if s.audit == nil {
		return
	}
	actorID := u.ID
	if actorID == "" {
		actorID = u.Username
	}
	if actorID == "" {
		actorID = "anonymous"
	}
	s.audit.Append(actorID, string(NormalizeRole(u.Role)), action, projectID, target, outcome, details)
}

func (s *Server) handleAuditExport(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.authorizeUserOrCI(w, r, "audit:read", true)
	if !ok {
		return
	}
	if !s.cfg.Integrated && actor.CI == nil && !actor.User.Role.CanApproveMain() {
		s.recordAudit(actor.User, "audit.export", "", "", "deny", map[string]string{"reason": "lead_reviewer_required"})
		writeAPIError(w, http.StatusForbidden, "lead_reviewer_required", "audit export requires Lead-Reviewer or Admin role")
		return
	}
	projectFilter := strings.TrimSpace(r.URL.Query().Get("project_id"))
	format := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("format")))
	if format == "" {
		format = "json"
	}

	switch format {
	case "json":
		raw, err := s.audit.ExportJSON(projectFilter)
		if err != nil {
			writeAPIError(w, http.StatusInternalServerError, "export_failed", err.Error())
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Disposition", `attachment; filename="nullpunkt-audit.json"`)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(raw)
	case "csv":
		raw, err := s.audit.ExportCSV(projectFilter)
		if err != nil {
			writeAPIError(w, http.StatusInternalServerError, "export_failed", err.Error())
			return
		}
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="nullpunkt-audit.csv"`)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(raw)
	default:
		writeAPIError(w, http.StatusBadRequest, "invalid_format", "format must be json or csv")
	}
}
