// Package server implements Gongjang Core's decoupled client-server backend.
// Singleplayer desktop sessions (via StartIntegrated on 127.0.0.1:0) and
// multi-user enterprise deployments share one HTTP/JSON + Server-Sent Events
// (SSE) wire protocol, optimistic concurrency control, RBAC permissions,
// Git-style structured VCS, zero-knowledge blind vaults, and pluggable remote
// compute execution.
package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// ServerVersion identifies the wire protocol and server implementation version.
const ServerVersion = "1.0.0"

// RevisionID is an opaque content-addressed revision identifier for a project document.
type RevisionID string

// DiffSummary describes the paths and human-readable summary of an applied mutation.
type DiffSummary struct {
	ChangedPaths []string `json:"changed_paths,omitempty"`
	HumanSummary string   `json:"human_summary,omitempty"`
}

// ProjectMeta holds non-domain-specific metadata extracted from a project document.
type ProjectMeta struct {
	Name           string `json:"name,omitempty"`
	Classification string `json:"classification,omitempty"`
	Description    string `json:"description,omitempty"`
}

// Role defines RBAC authorization levels for authenticated users.
type Role string

const (
	RoleAdmin        Role = "admin"
	RoleLead         Role = "lead"
	RoleLeadReviewer Role = "lead-reviewer"
	RoleEngineer     Role = "engineer"
	RoleViewer       Role = "viewer"
)

// NormalizeRole canonicalizes RBAC role strings (e.g. "Viewer", "Engineer",
// "Lead-Reviewer") into their canonical Role constants.
func NormalizeRole(r Role) Role {
	switch strings.ToLower(strings.TrimSpace(string(r))) {
	case "admin":
		return RoleAdmin
	case "lead":
		return RoleLead
	case "lead-reviewer", "lead_reviewer":
		return RoleLeadReviewer
	case "engineer":
		return RoleEngineer
	case "viewer":
		return RoleViewer
	default:
		return r
	}
}

// IsValid reports whether r is a recognized RBAC role.
func (r Role) IsValid() bool {
	switch NormalizeRole(r) {
	case RoleAdmin, RoleLead, RoleLeadReviewer, RoleEngineer, RoleViewer:
		return true
	default:
		return false
	}
}

// CanMutate reports whether a user with role r may create or mutate projects,
// feature branches, commits, review requests, tags, or vaults.
func (r Role) CanMutate() bool {
	switch NormalizeRole(r) {
	case RoleAdmin, RoleLead, RoleLeadReviewer, RoleEngineer:
		return true
	default:
		return false
	}
}

// CanApproveMain reports whether a user with role r may approve or reject
// revision review requests, push/merge directly to a protected main branch,
// publish governed organization library items, or record official design sign-offs.
func (r Role) CanApproveMain() bool {
	switch NormalizeRole(r) {
	case RoleAdmin, RoleLead, RoleLeadReviewer:
		return true
	default:
		return false
	}
}

// User represents an authenticated identity.
type User struct {
	ID          string `json:"id"`
	Username    string `json:"username"`
	DisplayName string `json:"display_name"`
	Role        Role   `json:"role"`
	ColorHex    string `json:"color_hex"`
}

// Session represents an active authenticated bearer token session.
type Session struct {
	Token     string    `json:"token"`
	User      User      `json:"user"`
	CreatedAt time.Time `json:"created_at"`
	ExpiresAt time.Time `json:"expires_at"`
}

// LoginRequest is the payload for POST /api/v1/auth/login.
type LoginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

// LoginResponse is returned by POST /api/v1/auth/login.
type LoginResponse struct {
	Token     string    `json:"token"`
	User      User      `json:"user"`
	ExpiresAt time.Time `json:"expires_at"`
}

// HealthResponse is returned by GET /api/v1/health.
type HealthResponse struct {
	Status       string    `json:"status"`
	Mode         string    `json:"mode"` // "integrated", "local-peer", or "enterprise"
	Version      string    `json:"version"`
	StartedAt    time.Time `json:"started_at"`
	UptimeSec    float64   `json:"uptime_sec"`
	ProjectCount int       `json:"project_count"`
	LicenseTier  string    `json:"license_tier,omitempty"`
	SeatsActive  int       `json:"seats_active"`
	SeatsMax     int       `json:"seats_max"`
}

// ProjectSummary describes a project in GET /api/v1/projects.
type ProjectSummary struct {
	ID             string     `json:"id"`
	Name           string     `json:"name"`
	Classification string     `json:"classification,omitempty"`
	Revision       RevisionID `json:"revision"`
	ActiveUsers    int        `json:"active_users"`
	UpdatedAt      time.Time  `json:"updated_at"`
}

// CreateProjectRequest is the payload for POST /api/v1/projects.
type CreateProjectRequest struct {
	ID          string          `json:"id,omitempty"`
	Name        string          `json:"name"`
	Template    string          `json:"template,omitempty"`
	Description string          `json:"description,omitempty"`
	Document    json.RawMessage `json:"document,omitempty"`
}

// ProjectSnapshot is returned by GET /api/v1/projects/{id}.
type ProjectSnapshot struct {
	ID          string              `json:"id"`
	Name        string              `json:"name"`
	Revision    RevisionID          `json:"revision"`
	Document    json.RawMessage     `json:"document"`
	Presence    map[string]Presence `json:"presence"`
	UpdatedAt   time.Time           `json:"updated_at"`
	RevisionSeq int64               `json:"revision_seq"`
}

// CommandEnvelope wraps an atomic mutation submitted to POST /api/v1/projects/{id}/commands.
// BaseRevision enforces optimistic concurrency control: if it does not match the
// room's current RevisionID, the server rejects the command with HTTP 409 Conflict.
type CommandEnvelope struct {
	BaseRevision RevisionID      `json:"base_revision"`
	Op           string          `json:"op"`
	Payload      json.RawMessage `json:"payload,omitempty"`
	Author       string          `json:"author,omitempty"`
	Description  string          `json:"description,omitempty"`
}

// CommandResult is returned when a command, undo, or redo succeeds.
type CommandResult struct {
	ProjectID      string          `json:"project_id"`
	Revision       RevisionID      `json:"revision"`
	ParentRevision RevisionID      `json:"parent_revision,omitempty"`
	Op             string          `json:"op"`
	Author         string          `json:"author"`
	Diff           DiffSummary     `json:"diff"`
	Document       json.RawMessage `json:"document"`
	RevisionSeq    int64           `json:"revision_seq"`
}

// ConflictError is returned with HTTP 409 Conflict when BaseRevision is stale.
type ConflictError struct {
	Code             string          `json:"code"`
	Message          string          `json:"message"`
	ExpectedRevision RevisionID      `json:"expected_revision"`
	CurrentRevision  RevisionID      `json:"current_revision"`
	CurrentDocument  json.RawMessage `json:"current_document,omitempty"`
}

func (e *ConflictError) Error() string {
	return e.Message
}

// APIError is the standard JSON error envelope for non-2xx responses.
type APIError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Status  int    `json:"status"`
}

func (e *APIError) Error() string {
	return e.Message
}

// Presence tracks a collaborator's live workspace focus inside a project room.
type Presence struct {
	UserID       string    `json:"user_id"`
	DisplayName  string    `json:"display_name"`
	ColorHex     string    `json:"color_hex"`
	ActiveMode   string    `json:"active_mode"`
	SelectedComp string    `json:"selected_comp"`
	UpdatedAt    time.Time `json:"updated_at"`
}

// ComputeDomain identifies a registered server-side compute domain (e.g. "aero", "sim", "drc").
type ComputeDomain string

// IsValid reports whether d is a syntactically valid compute domain identifier:
// 1..64 characters from [a-z0-9_-].
func (d ComputeDomain) IsValid() bool {
	if len(d) == 0 || len(d) > 64 {
		return false
	}
	for i := range len(d) {
		c := d[i]
		isLower := c >= 'a' && c <= 'z'
		isDigit := c >= '0' && c <= '9'
		if !isLower && !isDigit && c != '_' && c != '-' {
			return false
		}
	}
	return true
}

// ComputeRequest is the generic request envelope for POST /api/v1/projects/{id}/compute/{domain}.
type ComputeRequest struct {
	Params map[string]any `json:"params,omitempty"`
}

// ComputeResult is the response envelope for all server-side compute endpoints.
type ComputeResult struct {
	JobID      string         `json:"job_id"`
	ProjectID  string         `json:"project_id"`
	RevisionID RevisionID     `json:"revision_id"`
	Domain     ComputeDomain  `json:"domain"`
	Status     string         `json:"status"` // "completed" or "failed"
	ElapsedMS  int64          `json:"elapsed_ms"`
	Data       map[string]any `json:"data,omitempty"`
	Error      string         `json:"error,omitempty"`
}

// EventType identifies the kind of real-time SSE event broadcast in a project room.
type EventType string

const (
	EventRevisionApplied EventType = "revision_applied"
	EventPresenceUpdated EventType = "presence_updated"
	EventUserJoined      EventType = "user_joined"
	EventUserLeft        EventType = "user_left"
	EventJobProgress     EventType = "job_progress"
	EventJobCompleted    EventType = "job_completed"
)

// SSEEvent is the canonical envelope delivered over GET /api/v1/projects/{id}/events.
type SSEEvent struct {
	ID        int64           `json:"id"`
	Type      EventType       `json:"type"`
	ProjectID string          `json:"project_id"`
	Timestamp time.Time       `json:"timestamp"`
	Data      json.RawMessage `json:"data"`
}

// RevisionAppliedEvent is the Data payload for EventRevisionApplied.
type RevisionAppliedEvent struct {
	RevisionID     RevisionID `json:"revision_id"`
	ParentRevision RevisionID `json:"parent_revision,omitempty"`
	Op             string     `json:"op"`
	Author         string     `json:"author"`
	Summary        string     `json:"summary"`
	ChangedPaths   []string   `json:"changed_paths,omitempty"`
	RevisionSeq    int64      `json:"revision_seq"`
}

// PresenceUpdatedEvent is the Data payload for EventPresenceUpdated.
type PresenceUpdatedEvent struct {
	Presence Presence `json:"presence"`
}

// UserPresenceEvent is the Data payload for EventUserJoined and EventUserLeft.
type UserPresenceEvent struct {
	UserID      string `json:"user_id"`
	DisplayName string `json:"display_name"`
	Role        Role   `json:"role"`
	ColorHex    string `json:"color_hex"`
}

// JobProgressEvent is the Data payload for EventJobProgress.
type JobProgressEvent struct {
	JobID      string        `json:"job_id"`
	Domain     ComputeDomain `json:"domain"`
	RevisionID RevisionID    `json:"revision_id"`
	Author     string        `json:"author"`
	Stage      string        `json:"stage"`
	Progress   float64       `json:"progress"` // 0.0 to 1.0
}

// JobCompletedEvent is the Data payload for EventJobCompleted.
type JobCompletedEvent struct {
	JobID      string        `json:"job_id"`
	Domain     ComputeDomain `json:"domain"`
	RevisionID RevisionID    `json:"revision_id"`
	Author     string        `json:"author"`
	Status     string        `json:"status"`
	ElapsedMS  int64         `json:"elapsed_ms"`
	Error      string        `json:"error,omitempty"`
}

// CommandHandler executes a single named mutation operation against a project document.
type CommandHandler func(ctx context.Context, current json.RawMessage, env CommandEnvelope) (json.RawMessage, DiffSummary, error)

// DomainAdapter plugs domain-specific document canonicalization, templates, and
// commands into a generic Server (for Aperture, Trace, Keel, Camber, etc.).
type DomainAdapter interface {
	Canonicalize(raw json.RawMessage) (json.RawMessage, ProjectMeta, error)
	NewTemplate(template, name, description string) (json.RawMessage, error)
	ApplyCommand(ctx context.Context, current json.RawMessage, env CommandEnvelope) (json.RawMessage, DiffSummary, error)
	DerivedMetadataPaths() []string
}

// DefaultDomainAdapter provides a generic JSON document adapter supporting
// "replace" and "patch" commands so Server works out-of-the-box without custom wiring.
type DefaultDomainAdapter struct{}

// Canonicalize validates raw as JSON, re-marshals with deterministic key order,
// and extracts optional meta.{name,classification,description} fields.
func (DefaultDomainAdapter) Canonicalize(raw json.RawMessage) (json.RawMessage, ProjectMeta, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil, ProjectMeta{}, errors.New("empty document")
	}
	val, err := decodeCanonicalValue(trimmed)
	if err != nil {
		return nil, ProjectMeta{}, fmt.Errorf("invalid document json: %w", err)
	}
	canon, err := json.Marshal(val)
	if err != nil {
		return nil, ProjectMeta{}, fmt.Errorf("marshal canonical document: %w", err)
	}
	var meta ProjectMeta
	if root, ok := val.(map[string]any); ok {
		if m, ok := root["meta"].(map[string]any); ok {
			if s, ok := m["name"].(string); ok {
				meta.Name = s
			}
			if s, ok := m["classification"].(string); ok {
				meta.Classification = s
			}
			if s, ok := m["description"].(string); ok {
				meta.Description = s
			}
		}
		if meta.Name == "" {
			if s, ok := root["name"].(string); ok {
				meta.Name = s
			}
		}
	}
	return json.RawMessage(canon), meta, nil
}

// NewTemplate builds a minimal generic JSON document for a new project.
func (DefaultDomainAdapter) NewTemplate(template, name, description string) (json.RawMessage, error) {
	if strings.TrimSpace(name) == "" {
		name = "Untitled Project"
	}
	meta := map[string]any{
		"name": name,
	}
	if strings.TrimSpace(description) != "" {
		meta["description"] = description
	}
	if strings.TrimSpace(template) != "" {
		meta["template"] = template
	}
	raw, err := json.Marshal(map[string]any{"meta": meta})
	if err != nil {
		return nil, err
	}
	return json.RawMessage(raw), nil
}

// ApplyCommand supports built-in generic operations:
//   - "replace": replaces the entire document with env.Payload
//   - "patch": applies map[string]json.RawMessage path overrides via ApplyResolutions
func (DefaultDomainAdapter) ApplyCommand(_ context.Context, current json.RawMessage, env CommandEnvelope) (json.RawMessage, DiffSummary, error) {
	switch strings.ToLower(strings.TrimSpace(env.Op)) {
	case "replace":
		if len(bytes.TrimSpace(env.Payload)) == 0 {
			return nil, DiffSummary{}, errors.New("replace command requires payload")
		}
		summary := env.Description
		if summary == "" {
			summary = "Replace document"
		}
		return bytes.Clone(env.Payload), DiffSummary{
			ChangedPaths: []string{"*"},
			HumanSummary: summary,
		}, nil

	case "patch":
		var patches map[string]json.RawMessage
		if err := json.Unmarshal(env.Payload, &patches); err != nil {
			return nil, DiffSummary{}, fmt.Errorf("patch payload must be path->value JSON object: %w", err)
		}
		next, err := ApplyResolutions(current, patches)
		if err != nil {
			return nil, DiffSummary{}, err
		}
		paths := make([]string, 0, len(patches))
		for p := range patches {
			paths = append(paths, p)
		}
		summary := env.Description
		if summary == "" {
			summary = fmt.Sprintf("Patch %d path(s)", len(paths))
		}
		return json.RawMessage(next), DiffSummary{
			ChangedPaths: paths,
			HumanSummary: summary,
		}, nil

	default:
		return nil, DiffSummary{}, fmt.Errorf("unsupported command op %q", env.Op)
	}
}

// DerivedMetadataPaths returns no extra domain-specific derived paths.
func (DefaultDomainAdapter) DerivedMetadataPaths() []string {
	return nil
}
