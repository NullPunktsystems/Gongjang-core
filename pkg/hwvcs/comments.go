package hwvcs

import (
	"bytes"
	"github.com/NullPunktsystems/Gongjang-core/pkg/fastjson"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// TargetKind identifies what a review comment is pinned to. Kinds are open
// strings; the constants cover common PCB and airframe cases.
type TargetKind string

const (
	TargetComponent TargetKind = "component"
	TargetPin       TargetKind = "pin"
	TargetNet       TargetKind = "net"
	TargetTrace     TargetKind = "trace"
	TargetPart      TargetKind = "part"
	// TargetRegion pins a comment to a sphere (or circle in 2D) around Anchor.
	TargetRegion TargetKind = "region"
)

// Severity classifies the urgency of a review comment.
type Severity string

const (
	SeverityInfo    Severity = "INFO"
	SeverityWarn    Severity = "WARN"
	SeverityBug     Severity = "BUG"
	SeverityBlocker Severity = "BLOCKER"
)

// Rank returns a sortable rank where higher means more severe.
func (s Severity) Rank() int {
	switch s {
	case SeverityBlocker:
		return 4
	case SeverityBug:
		return 3
	case SeverityWarn:
		return 2
	default:
		return 1
	}
}

// Valid reports whether s is a recognized severity.
func (s Severity) Valid() bool {
	switch s {
	case SeverityInfo, SeverityWarn, SeverityBug, SeverityBlocker:
		return true
	default:
		return false
	}
}

// Status tracks whether a review thread is open or resolved.
type Status string

const (
	StatusOpen     Status = "OPEN"
	StatusResolved Status = "RESOLVED"
)

var (
	ErrCommentNotFound = errors.New("hwvcs: comment not found")
	ErrInvalidComment  = errors.New("hwvcs: invalid comment")
)

// Vec3 is a design-space anchor. 2D tools leave Z at zero.
type Vec3 struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
	Z float64 `json:"z"`
}

func (v Vec3) finite() bool { return isFinite(v.X) && isFinite(v.Y) && isFinite(v.Z) }

// Target pins a comment to an entity (Ref such as "U1", "U1.14", "wing_spar_l")
// or, for TargetRegion, to a sphere of Radius around the comment Anchor.
type Target struct {
	Kind   TargetKind `json:"kind"`
	Ref    string     `json:"ref,omitempty"`
	Radius float64    `json:"radius,omitempty"`
}

// Reply is a follow-up message in a review thread.
type Reply struct {
	ID        string    `json:"id"`
	Author    string    `json:"author"`
	Body      string    `json:"body"`
	CreatedAt time.Time `json:"created_at"`
}

// Comment is a spatially anchored, entity-pinned design review thread.
type Comment struct {
	ID           string     `json:"id"`
	Target       Target     `json:"target"`
	Anchor       Vec3       `json:"anchor"`
	Author       string     `json:"author"`
	Title        string     `json:"title,omitempty"`
	Body         string     `json:"body"`
	Severity     Severity   `json:"severity"`
	Status       Status     `json:"status"`
	CommitID     string     `json:"commit_id,omitempty"`
	CreatedAt    time.Time  `json:"created_at"`
	ResolvedAt   *time.Time `json:"resolved_at,omitempty"`
	ResolvedBy   string     `json:"resolved_by,omitempty"`
	SuggestedFix string     `json:"suggested_fix,omitempty"`
	Replies      []Reply    `json:"replies"`
}

// FocusTarget is a camera jump target for a comment.
type FocusTarget struct {
	Kind   TargetKind `json:"kind"`
	Ref    string     `json:"ref"`
	Anchor Vec3       `json:"anchor"`
	Radius float64    `json:"radius"`
	Label  string     `json:"label"`
}

// Focus returns a camera target framing the comment. defaultRadius is used
// unless the comment targets a larger region.
func (c Comment) Focus(defaultRadius float64) FocusTarget {
	label := c.Title
	if label == "" {
		label = c.Target.Ref
	}
	if label == "" {
		label = c.ID
	}
	radius := defaultRadius
	if c.Target.Kind == TargetRegion && c.Target.Radius > radius {
		radius = c.Target.Radius
	}
	return FocusTarget{Kind: c.Target.Kind, Ref: c.Target.Ref, Anchor: c.Anchor, Radius: radius, Label: label}
}

// Filter restricts Filter results; zero-valued fields match everything.
type Filter struct {
	Kind     TargetKind `json:"kind,omitempty"`
	Ref      string     `json:"ref,omitempty"`
	Author   string     `json:"author,omitempty"`
	CommitID string     `json:"commit_id,omitempty"` // prefix match
	Severity Severity   `json:"severity,omitempty"`
	Status   Status     `json:"status,omitempty"`
}

func (f Filter) match(c *Comment) bool {
	return (f.Kind == "" || c.Target.Kind == f.Kind) &&
		(f.Ref == "" || strings.EqualFold(c.Target.Ref, f.Ref)) &&
		(f.Author == "" || strings.EqualFold(c.Author, f.Author)) &&
		(f.CommitID == "" || strings.HasPrefix(c.CommitID, f.CommitID)) &&
		(f.Severity == "" || c.Severity == f.Severity) &&
		(f.Status == "" || c.Status == f.Status)
}

// CommentStore is a concurrency-safe store of review threads. The zero value
// is ready to use. It must not be copied after first use.
type CommentStore struct {
	mu       sync.RWMutex
	nextSeq  int
	comments []Comment
}

// NewCommentStore returns an empty store.
func NewCommentStore() *CommentStore {
	return &CommentStore{comments: []Comment{}}
}

// Add validates c, assigns an ID, defaults, and timestamp, and stores it.
func (s *CommentStore) Add(c Comment) (Comment, error) {
	if err := normalizeComment(&c); err != nil {
		return Comment{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if c.ID == "" {
		for c.ID == "" || s.indexLocked(c.ID) >= 0 {
			s.nextSeq++
			c.ID = fmt.Sprintf("CMT-%04d", s.nextSeq)
		}
	} else if s.indexLocked(c.ID) >= 0 {
		return Comment{}, fmt.Errorf("%w: duplicate id %q", ErrInvalidComment, c.ID)
	}
	s.comments = append(s.comments, cloneComment(c))
	return cloneComment(c), nil
}

// Reply appends a reply to a thread.
func (s *CommentStore) Reply(commentID, author, body string) (Reply, error) {
	body = strings.TrimSpace(body)
	if body == "" {
		return Reply{}, fmt.Errorf("%w: reply body is required", ErrInvalidComment)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.indexLocked(commentID)
	if i < 0 {
		return Reply{}, fmt.Errorf("%w: %q", ErrCommentNotFound, commentID)
	}
	return s.appendReplyLocked(i, author, body), nil
}

// Resolve marks a thread RESOLVED, recording who resolved it and an optional
// closing note as a reply.
func (s *CommentStore) Resolve(commentID, resolvedBy, note string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.indexLocked(commentID)
	if i < 0 {
		return fmt.Errorf("%w: %q", ErrCommentNotFound, commentID)
	}
	now := time.Now().UTC()
	s.comments[i].Status = StatusResolved
	s.comments[i].ResolvedAt = &now
	s.comments[i].ResolvedBy = normalizeAuthor(resolvedBy)
	if note = strings.TrimSpace(note); note != "" {
		s.appendReplyLocked(i, resolvedBy, "RESOLVED: "+note)
	}
	return nil
}

// Reopen marks a thread OPEN again.
func (s *CommentStore) Reopen(commentID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.indexLocked(commentID)
	if i < 0 {
		return fmt.Errorf("%w: %q", ErrCommentNotFound, commentID)
	}
	s.comments[i].Status = StatusOpen
	s.comments[i].ResolvedAt = nil
	s.comments[i].ResolvedBy = ""
	return nil
}

// Delete removes a thread.
func (s *CommentStore) Delete(commentID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.indexLocked(commentID)
	if i < 0 {
		return fmt.Errorf("%w: %q", ErrCommentNotFound, commentID)
	}
	s.comments = slices.Delete(s.comments, i, i+1)
	return nil
}

// Get returns a copy of one thread.
func (s *CommentStore) Get(commentID string) (Comment, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	i := s.indexLocked(commentID)
	if i < 0 {
		return Comment{}, false
	}
	return cloneComment(s.comments[i]), true
}

// Len returns the number of stored threads.
func (s *CommentStore) Len() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.comments)
}

// List returns all threads: open first, then by severity, then newest first.
func (s *CommentStore) List() []Comment {
	return s.Filter(Filter{})
}

// Filter returns sorted copies of threads matching f.
func (s *CommentStore) Filter(f Filter) []Comment {
	return s.collect(f.match)
}

// Near returns threads whose anchor lies within radius of center in 3D. A
// region target's own radius extends its reach.
func (s *CommentStore) Near(center Vec3, radius float64) []Comment {
	if !center.finite() || !isFinite(radius) || radius < 0 {
		return []Comment{}
	}
	return s.collect(func(c *Comment) bool {
		d := math.Sqrt(sq(c.Anchor.X-center.X) + sq(c.Anchor.Y-center.Y) + sq(c.Anchor.Z-center.Z))
		return d <= reach(c, radius)
	})
}

// Near2D is Near projected onto the XY plane (Z ignored), for board-space tools.
func (s *CommentStore) Near2D(x, y, radius float64) []Comment {
	if !isFinite(x) || !isFinite(y) || !isFinite(radius) || radius < 0 {
		return []Comment{}
	}
	return s.collect(func(c *Comment) bool {
		return math.Hypot(c.Anchor.X-x, c.Anchor.Y-y) <= reach(c, radius)
	})
}

// OpenBlockers returns unresolved BLOCKER threads.
func (s *CommentStore) OpenBlockers() []Comment {
	return s.collect(func(c *Comment) bool {
		return c.Status == StatusOpen && c.Severity == SeverityBlocker
	})
}

// OpenBlockerCount returns the number of unresolved BLOCKER threads.
func (s *CommentStore) OpenBlockerCount() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	n := 0
	for i := range s.comments {
		if s.comments[i].Status == StatusOpen && s.comments[i].Severity == SeverityBlocker {
			n++
		}
	}
	return n
}

type storeJSON struct {
	Comments []Comment `json:"comments"`
	NextSeq  int       `json:"next_seq"`
}

// MarshalJSON encodes the store as {"comments": [...], "next_seq": n}.
func (s *CommentStore) MarshalJSON() ([]byte, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := storeJSON{Comments: make([]Comment, 0, len(s.comments)), NextSeq: s.nextSeq}
	for _, c := range s.comments {
		out.Comments = append(out.Comments, cloneComment(c))
	}
	return fastjson.Marshal(out)
}

// UnmarshalJSON accepts the object form written by MarshalJSON or a bare
// JSON array of comments.
func (s *CommentStore) UnmarshalJSON(data []byte) error {
	var in storeJSON
	if trimmed := bytes.TrimSpace(data); len(trimmed) > 0 && trimmed[0] == '[' {
		if err := fastjson.Unmarshal(trimmed, &in.Comments); err != nil {
			return fmt.Errorf("hwvcs: unmarshal comments: %w", err)
		}
	} else if err := fastjson.Unmarshal(data, &in); err != nil {
		return fmt.Errorf("hwvcs: unmarshal comments: %w", err)
	}
	comments := make([]Comment, 0, len(in.Comments))
	seen := map[string]bool{}
	maxSeq := max(in.NextSeq, len(in.Comments))
	for _, c := range in.Comments {
		if c.ID == "" || seen[c.ID] {
			return fmt.Errorf("%w: missing or duplicate id %q", ErrInvalidComment, c.ID)
		}
		seen[c.ID] = true
		if len(c.ID) > 4 && strings.EqualFold(c.ID[:4], "CMT-") {
			if n, err := strconv.Atoi(c.ID[4:]); err == nil && n > maxSeq {
				maxSeq = n
			}
		}
		if c.Replies == nil {
			c.Replies = []Reply{}
		}
		comments = append(comments, cloneComment(c))
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.comments = comments
	s.nextSeq = maxSeq
	return nil
}

// SaveToFile atomically writes the store as JSON (0600) with traversal and
// symlink protection.
func (s *CommentStore) SaveToFile(path string) error {
	data, err := fastjson.MarshalIndent(s, "", "  ")
	if err != nil {
		return fmt.Errorf("hwvcs: marshal comments: %w", err)
	}
	return writeFileSafe(path, data)
}

// LoadCommentsFromFile reads a store written by SaveToFile.
func LoadCommentsFromFile(path string) (*CommentStore, error) {
	data, err := readFileSafe(path)
	if err != nil {
		return nil, err
	}
	s := NewCommentStore()
	if err := fastjson.Unmarshal(data, s); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *CommentStore) collect(keep func(*Comment) bool) []Comment {
	s.mu.RLock()
	out := []Comment{}
	for i := range s.comments {
		if keep(&s.comments[i]) {
			out = append(out, cloneComment(s.comments[i]))
		}
	}
	s.mu.RUnlock()
	slices.SortFunc(out, compareComments)
	return out
}

func (s *CommentStore) indexLocked(id string) int {
	for i := range s.comments {
		if s.comments[i].ID == id {
			return i
		}
	}
	return -1
}

func (s *CommentStore) appendReplyLocked(i int, author, body string) Reply {
	r := Reply{
		ID:        fmt.Sprintf("%s-R%d", s.comments[i].ID, len(s.comments[i].Replies)+1),
		Author:    normalizeAuthor(author),
		Body:      body,
		CreatedAt: time.Now().UTC(),
	}
	s.comments[i].Replies = append(s.comments[i].Replies, r)
	return r
}

func normalizeComment(c *Comment) error {
	c.ID = strings.TrimSpace(c.ID)
	c.Target.Ref = strings.TrimSpace(c.Target.Ref)
	c.Title = strings.TrimSpace(c.Title)
	c.Body = strings.TrimSpace(c.Body)
	c.Author = normalizeAuthor(c.Author)

	switch {
	case c.Target.Kind == "":
		return fmt.Errorf("%w: target kind is required", ErrInvalidComment)
	case c.Target.Kind == TargetRegion:
		if !isFinite(c.Target.Radius) || c.Target.Radius <= 0 {
			return fmt.Errorf("%w: region target requires a finite radius > 0", ErrInvalidComment)
		}
	case c.Target.Ref == "":
		return fmt.Errorf("%w: target ref is required for %s", ErrInvalidComment, c.Target.Kind)
	}
	if c.Title == "" && c.Body == "" {
		return fmt.Errorf("%w: title or body is required", ErrInvalidComment)
	}
	if !c.Anchor.finite() {
		return fmt.Errorf("%w: non-finite anchor coordinates", ErrInvalidComment)
	}
	if c.Severity == "" {
		c.Severity = SeverityInfo
	}
	if !c.Severity.Valid() {
		return fmt.Errorf("%w: unsupported severity %q", ErrInvalidComment, c.Severity)
	}
	switch c.Status {
	case "":
		c.Status = StatusOpen
	case StatusOpen, StatusResolved:
	default:
		return fmt.Errorf("%w: unsupported status %q", ErrInvalidComment, c.Status)
	}
	if c.CreatedAt.IsZero() {
		c.CreatedAt = time.Now().UTC()
	}
	if c.Replies == nil {
		c.Replies = []Reply{}
	}
	return nil
}

func reach(c *Comment, radius float64) float64 {
	if c.Target.Kind == TargetRegion {
		radius += c.Target.Radius
	}
	return radius + 1e-9
}

func cloneComment(c Comment) Comment {
	cp := c
	if c.ResolvedAt != nil {
		t := *c.ResolvedAt
		cp.ResolvedAt = &t
	}
	cp.Replies = append([]Reply{}, c.Replies...)
	return cp
}

func compareComments(a, b Comment) int {
	if ao, bo := a.Status == StatusOpen, b.Status == StatusOpen; ao != bo {
		if ao {
			return -1
		}
		return 1
	}
	if ra, rb := a.Severity.Rank(), b.Severity.Rank(); ra != rb {
		return rb - ra
	}
	if !a.CreatedAt.Equal(b.CreatedAt) {
		if a.CreatedAt.After(b.CreatedAt) {
			return -1
		}
		return 1
	}
	return strings.Compare(a.ID, b.ID)
}

func sq(v float64) float64 { return v * v }

func isFinite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }
