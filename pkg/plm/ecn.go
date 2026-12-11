package plm

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"
)

// ECNStatus defines the engineering change notice lifecycle state.
type ECNStatus string

const (
	ECNDraft    ECNStatus = "Draft"
	ECNInReview ECNStatus = "InReview"
	ECNApproved ECNStatus = "Approved"
	ECNReleased ECNStatus = "Released"
)

// ECNTransition records an audited state transition on an ECN.
type ECNTransition struct {
	From      ECNStatus `json:"from"`
	To        ECNStatus `json:"to"`
	Actor     string    `json:"actor"`
	Comment   string    `json:"comment,omitempty"`
	Timestamp string    `json:"timestamp_utc"`
}

// ECN represents an Engineering Change Notice linking two model revisions and
// tracking affected BOM parts through formal release governance.
type ECN struct {
	ID            string          `json:"id"` // e.g. ECN-0001
	Title         string          `json:"title"`
	Description   string          `json:"description,omitempty"`
	Rationale     string          `json:"rationale"`
	Status        ECNStatus       `json:"status"`
	FromRevision  string          `json:"from_revision"`
	ToRevision    string          `json:"to_revision"`
	AffectedParts []string        `json:"affected_parts"`
	Author        string          `json:"author"`
	Approver      string          `json:"approver,omitempty"`
	CreatedAtUTC  string          `json:"created_at_utc"`
	UpdatedAtUTC  string          `json:"updated_at_utc"`
	History       []ECNTransition `json:"history"`
}

// CreateECNInput supplies the fields required to open a new ECN.
type CreateECNInput struct {
	Title         string   `json:"title"`
	Description   string   `json:"description,omitempty"`
	Rationale     string   `json:"rationale"`
	FromRevision  string   `json:"from_revision"`
	ToRevision    string   `json:"to_revision"`
	AffectedParts []string `json:"affected_parts"`
	Author        string   `json:"author"`
}

// ECNStore manages ECN creation, workflow state transitions, and JSON export.
type ECNStore struct {
	mu      sync.RWMutex
	seq     int
	records []*ECN
	byID    map[string]*ECN
}

// NewECNStore constructs an empty thread-safe ECNStore.
func NewECNStore() *ECNStore {
	return &ECNStore{
		byID: make(map[string]*ECN),
	}
}

// Create opens a new ECN in Draft state with a sequential ID (ECN-0001, ...).
func (s *ECNStore) Create(in CreateECNInput) (ECN, error) {
	if strings.TrimSpace(in.Title) == "" {
		return ECN{}, fmt.Errorf("plm: ECN title is required")
	}
	if strings.TrimSpace(in.ToRevision) == "" {
		return ECN{}, fmt.Errorf("plm: ECN to_revision is required")
	}
	author := strings.TrimSpace(in.Author)
	if author == "" {
		author = "chief-engineer"
	}

	now := time.Now().UTC().Format(time.RFC3339)

	s.mu.Lock()
	defer s.mu.Unlock()

	s.seq++
	id := fmt.Sprintf("ECN-%04d", s.seq)
	parts := make([]string, len(in.AffectedParts))
	copy(parts, in.AffectedParts)

	rec := &ECN{
		ID:            id,
		Title:         strings.TrimSpace(in.Title),
		Description:   strings.TrimSpace(in.Description),
		Rationale:     strings.TrimSpace(in.Rationale),
		Status:        ECNDraft,
		FromRevision:  strings.TrimSpace(in.FromRevision),
		ToRevision:    strings.TrimSpace(in.ToRevision),
		AffectedParts: parts,
		Author:        author,
		CreatedAtUTC:  now,
		UpdatedAtUTC:  now,
		History: []ECNTransition{{
			From:      "",
			To:        ECNDraft,
			Actor:     author,
			Comment:   "ECN created",
			Timestamp: now,
		}},
	}
	s.records = append(s.records, rec)
	s.byID[id] = rec
	return cloneECN(rec), nil
}

// Transition advances an ECN strictly along the governance workflow:
// Draft -> InReview -> Approved -> Released (and InReview -> Draft for rework).
func (s *ECNStore) Transition(id string, target ECNStatus, actor, comment string) (ECN, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	rec, ok := s.byID[id]
	if !ok {
		return ECN{}, fmt.Errorf("plm: ECN %q not found", id)
	}
	if !validECNTransition(rec.Status, target) {
		return ECN{}, fmt.Errorf("plm: invalid ECN transition %s -> %s for %s", rec.Status, target, id)
	}
	if strings.TrimSpace(actor) == "" {
		actor = "ccb-reviewer"
	}
	now := time.Now().UTC().Format(time.RFC3339)
	prev := rec.Status
	rec.Status = target
	rec.UpdatedAtUTC = now
	if target == ECNApproved || target == ECNReleased {
		rec.Approver = actor
	}
	rec.History = append(rec.History, ECNTransition{
		From:      prev,
		To:        target,
		Actor:     actor,
		Comment:   comment,
		Timestamp: now,
	})
	return cloneECN(rec), nil
}

// Get retrieves a copy of a single ECN by ID.
func (s *ECNStore) Get(id string) (ECN, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	rec, ok := s.byID[id]
	if !ok {
		return ECN{}, false
	}
	return cloneECN(rec), true
}

// List returns copies of all ECNs in creation order.
func (s *ECNStore) List() []ECN {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]ECN, len(s.records))
	for i, r := range s.records {
		out[i] = cloneECN(r)
	}
	return out
}

// ExportJSON serializes the entire ECN ledger to indented JSON.
func (s *ECNStore) ExportJSON() ([]byte, error) {
	list := s.List()
	return json.MarshalIndent(map[string]any{
		"schema": "aperture.plm.ecn_ledger.v1",
		"count":  len(list),
		"ecns":   list,
	}, "", "  ")
}

// ExportECNJSON serializes a single ECN to indented JSON.
func (s *ECNStore) ExportECNJSON(id string) ([]byte, error) {
	rec, ok := s.Get(id)
	if !ok {
		return nil, fmt.Errorf("plm: ECN %q not found", id)
	}
	return json.MarshalIndent(rec, "", "  ")
}

func validECNTransition(from, to ECNStatus) bool {
	switch from {
	case ECNDraft:
		return to == ECNInReview
	case ECNInReview:
		return to == ECNApproved || to == ECNDraft
	case ECNApproved:
		return to == ECNReleased
	case ECNReleased:
		return false
	default:
		return false
	}
}

func cloneECN(src *ECN) ECN {
	cp := *src
	if src.AffectedParts != nil {
		cp.AffectedParts = make([]string, len(src.AffectedParts))
		copy(cp.AffectedParts, src.AffectedParts)
	}
	if src.History != nil {
		cp.History = make([]ECNTransition, len(src.History))
		copy(cp.History, src.History)
	}
	return cp
}
