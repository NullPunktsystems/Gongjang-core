package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/NullPunktsystems/Gongjang-core/pkg/safeio"
)

// LibraryCategory enumerates governed organization library item domains (#158).
type LibraryCategory string

const (
	LibraryCategoryAirfoil         LibraryCategory = "airfoil"
	LibraryCategoryMotor           LibraryCategory = "motor"
	LibraryCategoryBattery         LibraryCategory = "battery"
	LibraryCategoryMaterial        LibraryCategory = "material"
	LibraryCategoryDrawingTemplate LibraryCategory = "drawing_template"
	LibraryCategoryReportTemplate  LibraryCategory = "report_template"

	// DefaultDrawingStandard is the civilian drawing & report template standard.
	DefaultDrawingStandard = "ASME Y14.5 / ISO 128"

	maxLibraryPayloadBytes = 8 << 20
)

var (
	ErrLibraryIntegrityMismatch = errors.New("library: SHA-256 content integrity check failed")
	ErrLibraryVersionExists     = errors.New("library: immutable version already exists")
	ErrLibraryNotFound          = errors.New("library: entry not found")
)

// IsValid reports whether c is a supported organization library category.
func (c LibraryCategory) IsValid() bool {
	switch c {
	case LibraryCategoryAirfoil, LibraryCategoryMotor, LibraryCategoryBattery,
		LibraryCategoryMaterial, LibraryCategoryDrawingTemplate, LibraryCategoryReportTemplate:
		return true
	default:
		return false
	}
}

// OrgLibraryEntry represents an immutable versioned component, airfoil, material, or ASME/ISO template.
type OrgLibraryEntry struct {
	Category    LibraryCategory `json:"category"`
	Slug        string          `json:"slug"`
	Name        string          `json:"name"`
	Version     string          `json:"version"`
	Standard    string          `json:"standard,omitempty"`
	ContentType string          `json:"content_type"`
	SHA256      string          `json:"sha256"`
	SizeBytes   int             `json:"size_bytes"`
	Metadata    map[string]any  `json:"metadata,omitempty"`
	Payload     []byte          `json:"payload,omitempty"`
	PublishedBy string          `json:"published_by"`
	PublishedAt time.Time       `json:"published_at"`
}

// PublishLibraryItemRequest is the payload for POST /api/v1/library/items.
type PublishLibraryItemRequest struct {
	Category       LibraryCategory `json:"category"`
	Slug           string          `json:"slug"`
	Name           string          `json:"name"`
	Version        string          `json:"version"`
	Standard       string          `json:"standard,omitempty"`
	ContentType    string          `json:"content_type,omitempty"`
	ExpectedSHA256 string          `json:"expected_sha256,omitempty"`
	Metadata       map[string]any  `json:"metadata,omitempty"`
	Payload        []byte          `json:"payload"`
}

type semverTuple struct {
	major int
	minor int
	patch int
	raw   string
	ok    bool
}

func parseLibraryVersion(raw string) (string, semverTuple, error) {
	v := strings.TrimSpace(raw)
	if v == "" || len(v) > 48 || strings.Contains(v, "..") || strings.ContainsAny(v, "/\\ \t\r\n") {
		return "", semverTuple{}, errors.New("library: version must be non-empty semver (e.g. 1.0.0) or rev-N without path characters")
	}
	trimmed := strings.TrimPrefix(v, "v")
	parts := strings.Split(trimmed, ".")
	if len(parts) == 3 {
		maj, err1 := strconv.Atoi(parts[0])
		minV, err2 := strconv.Atoi(parts[1])
		pat, err3 := strconv.Atoi(strings.Split(parts[2], "-")[0])
		if err1 == nil && err2 == nil && err3 == nil && maj >= 0 && minV >= 0 && pat >= 0 {
			return trimmed, semverTuple{major: maj, minor: minV, patch: pat, raw: trimmed, ok: true}, nil
		}
	}
	for i := range len(v) {
		c := v[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '.' || c == '-' || c == '_') {
			return "", semverTuple{}, fmt.Errorf("library: invalid character in version %q", raw)
		}
	}
	return v, semverTuple{raw: v}, nil
}

func compareLibraryVersions(a, b string) int {
	_, ta, _ := parseLibraryVersion(a)
	_, tb, _ := parseLibraryVersion(b)
	if ta.ok && tb.ok {
		if ta.major != tb.major {
			return ta.major - tb.major
		}
		if ta.minor != tb.minor {
			return ta.minor - tb.minor
		}
		if ta.patch != tb.patch {
			return ta.patch - tb.patch
		}
	}
	return strings.Compare(a, b)
}

func sanitizeLibrarySlug(raw string) string {
	raw = strings.ToLower(strings.TrimSpace(raw))
	if strings.Contains(raw, "..") {
		return ""
	}
	var b strings.Builder
	for _, r := range raw {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.' {
			b.WriteRune(r)
		} else if r == ' ' {
			b.WriteByte('-')
		}
	}
	return strings.Trim(b.String(), "-_.")
}

func validateLibraryPayload(cat LibraryCategory, standard string, payload []byte, meta map[string]any) (string, string, error) {
	if len(payload) == 0 {
		return "", "", errors.New("library: payload must not be empty")
	}
	if len(payload) > maxLibraryPayloadBytes {
		return "", "", errors.New("library: payload exceeds 8 MiB limit")
	}
	std := strings.TrimSpace(standard)
	if strings.Contains(strings.ToUpper(std), "MIL-DTL") {
		return "", "", errors.New("library: only civilian ASME Y14.5 / ISO 128 standards are supported")
	}

	switch cat {
	case LibraryCategoryAirfoil:
		// Validate Selig/Lednicer .dat coordinate format (>= 3 finite coordinate pairs).
		lines := strings.Split(string(payload), "\n")
		coordCount := 0
		for _, ln := range lines {
			fields := strings.Fields(strings.TrimSpace(ln))
			if len(fields) == 2 {
				x, errX := strconv.ParseFloat(fields[0], 64)
				y, errY := strconv.ParseFloat(fields[1], 64)
				if errX == nil && errY == nil && !math.IsNaN(x) && !math.IsInf(x, 0) && !math.IsNaN(y) && !math.IsInf(y, 0) {
					coordCount++
				}
			}
		}
		if coordCount < 3 {
			return "", "", errors.New("library: airfoil .dat payload must contain at least 3 finite (x, y) coordinate rows")
		}
		return "text/plain; charset=utf-8", std, nil

	case LibraryCategoryMaterial:
		var m map[string]any
		if err := json.Unmarshal(payload, &m); err != nil {
			return "", "", fmt.Errorf("library: material payload must be valid JSON: %w", err)
		}
		if rawRho, ok := m["density_kg_m3"]; ok {
			rho, isNum := rawRho.(float64)
			if !isNum || math.IsNaN(rho) || math.IsInf(rho, 0) || rho <= 0 {
				return "", "", errors.New("library: material density_kg_m3 must be a finite positive number")
			}
		} else if meta != nil {
			if rawRho, ok := meta["density_kg_m3"]; ok {
				if rho, isNum := rawRho.(float64); !isNum || math.IsNaN(rho) || math.IsInf(rho, 0) || rho <= 0 {
					return "", "", errors.New("library: metadata density_kg_m3 must be a finite positive number")
				}
			}
		}
		return "application/json", std, nil

	case LibraryCategoryMotor, LibraryCategoryBattery:
		var m map[string]any
		if err := json.Unmarshal(payload, &m); err != nil {
			return "", "", fmt.Errorf("library: %s payload must be valid JSON: %w", cat, err)
		}
		return "application/json", std, nil

	case LibraryCategoryDrawingTemplate, LibraryCategoryReportTemplate:
		if std == "" {
			std = DefaultDrawingStandard
		}
		return "application/json", std, nil

	default:
		return "", "", fmt.Errorf("library: unsupported category %q", cat)
	}
}

type orgLibraryStore struct {
	mu    sync.RWMutex
	dir   string
	nowFn func() time.Time
	// items[category][slug][version] -> *OrgLibraryEntry
	items map[LibraryCategory]map[string]map[string]*OrgLibraryEntry
}

func newOrgLibraryStore(dir string, nowFn func() time.Time) (*orgLibraryStore, error) {
	if nowFn == nil {
		nowFn = func() time.Time { return time.Now().UTC() }
	}
	st := &orgLibraryStore{
		dir:   strings.TrimSpace(dir),
		nowFn: nowFn,
		items: make(map[LibraryCategory]map[string]map[string]*OrgLibraryEntry),
	}
	if st.dir != "" {
		if err := st.loadFromDisk(); err != nil {
			return nil, err
		}
	}
	return st, nil
}

func (st *orgLibraryStore) loadFromDisk() error {
	entries, err := os.ReadDir(st.dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("library: read dir: %w", err)
	}
	for _, de := range entries {
		if de.IsDir() || !strings.HasSuffix(de.Name(), ".json") {
			continue
		}
		raw, err := safeio.ReadFileBounded(filepath.Join(st.dir, de.Name()), maxLibraryPayloadBytes+64<<10)
		if err != nil {
			continue
		}
		var item OrgLibraryEntry
		if err := json.Unmarshal(raw, &item); err != nil || !item.Category.IsValid() {
			continue
		}
		if err := VerifyLibraryEntrySHA256(item); err != nil {
			return err
		}
		st.insertLocked(&item)
	}
	return nil
}

func (st *orgLibraryStore) insertLocked(e *OrgLibraryEntry) {
	byCat := st.items[e.Category]
	if byCat == nil {
		byCat = make(map[string]map[string]*OrgLibraryEntry)
		st.items[e.Category] = byCat
	}
	bySlug := byCat[e.Slug]
	if bySlug == nil {
		bySlug = make(map[string]*OrgLibraryEntry)
		byCat[e.Slug] = bySlug
	}
	bySlug[e.Version] = e
}

// VerifyLibraryEntrySHA256 verifies that e.Payload hashes to e.SHA256.
func VerifyLibraryEntrySHA256(e OrgLibraryEntry) error {
	sum := sha256.Sum256(e.Payload)
	got := hex.EncodeToString(sum[:])
	if subtle.ConstantTimeCompare([]byte(strings.ToLower(strings.TrimSpace(e.SHA256))), []byte(got)) != 1 {
		return fmt.Errorf("%w: expected %s, computed %s", ErrLibraryIntegrityMismatch, e.SHA256, got)
	}
	return nil
}

func cloneLibraryEntry(e *OrgLibraryEntry, includePayload bool) OrgLibraryEntry {
	out := *e
	if includePayload {
		out.Payload = bytes.Clone(e.Payload)
	} else {
		out.Payload = nil
	}
	if len(e.Metadata) > 0 {
		raw, _ := json.Marshal(e.Metadata)
		_ = json.Unmarshal(raw, &out.Metadata)
	}
	return out
}

func (st *orgLibraryStore) publish(req PublishLibraryItemRequest, author string) (OrgLibraryEntry, error) {
	if !req.Category.IsValid() {
		return OrgLibraryEntry{}, fmt.Errorf("library: invalid category %q", req.Category)
	}
	slug := sanitizeLibrarySlug(req.Slug)
	if slug == "" {
		slug = sanitizeLibrarySlug(req.Name)
	}
	if slug == "" {
		return OrgLibraryEntry{}, errors.New("library: valid slug or name is required")
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = slug
	}
	ver, _, err := parseLibraryVersion(req.Version)
	if err != nil {
		return OrgLibraryEntry{}, err
	}
	defaultCT, normStd, err := validateLibraryPayload(req.Category, req.Standard, req.Payload, req.Metadata)
	if err != nil {
		return OrgLibraryEntry{}, err
	}
	ct := strings.TrimSpace(req.ContentType)
	if ct == "" {
		ct = defaultCT
	}

	sum := sha256.Sum256(req.Payload)
	shaHex := hex.EncodeToString(sum[:])
	if exp := strings.ToLower(strings.TrimSpace(req.ExpectedSHA256)); exp != "" {
		if subtle.ConstantTimeCompare([]byte(exp), []byte(shaHex)) != 1 {
			return OrgLibraryEntry{}, fmt.Errorf("%w: expected %s, got %s", ErrLibraryIntegrityMismatch, exp, shaHex)
		}
	}

	st.mu.Lock()
	defer st.mu.Unlock()

	if byCat := st.items[req.Category]; byCat != nil {
		if bySlug := byCat[slug]; bySlug != nil {
			if _, exists := bySlug[ver]; exists {
				return OrgLibraryEntry{}, fmt.Errorf("%w: %s/%s@%s", ErrLibraryVersionExists, req.Category, slug, ver)
			}
		}
	}

	entry := &OrgLibraryEntry{
		Category:    req.Category,
		Slug:        slug,
		Name:        name,
		Version:     ver,
		Standard:    normStd,
		ContentType: ct,
		SHA256:      shaHex,
		SizeBytes:   len(req.Payload),
		Payload:     bytes.Clone(req.Payload),
		PublishedBy: author,
		PublishedAt: st.nowFn().UTC(),
	}
	if len(req.Metadata) > 0 {
		raw, _ := json.Marshal(req.Metadata)
		_ = json.Unmarshal(raw, &entry.Metadata)
	}

	if st.dir != "" {
		if err := os.MkdirAll(st.dir, 0o750); err != nil {
			return OrgLibraryEntry{}, err
		}
		fname := fmt.Sprintf("%s__%s__%s.json", entry.Category, entry.Slug, entry.Version)
		raw, err := json.Marshal(entry)
		if err != nil {
			return OrgLibraryEntry{}, err
		}
		if err := safeio.WriteFileAtomic(filepath.Join(st.dir, fname), raw, 0o600); err != nil {
			return OrgLibraryEntry{}, err
		}
	}
	st.insertLocked(entry)
	return cloneLibraryEntry(entry, true), nil
}

func (st *orgLibraryStore) listLatest(catFilter LibraryCategory) []OrgLibraryEntry {
	st.mu.RLock()
	var out []OrgLibraryEntry
	for cat, byCat := range st.items {
		if catFilter != "" && cat != catFilter {
			continue
		}
		for _, bySlug := range byCat {
			var latest *OrgLibraryEntry
			for _, item := range bySlug {
				if latest == nil || compareLibraryVersions(item.Version, latest.Version) > 0 {
					latest = item
				}
			}
			if latest != nil {
				out = append(out, cloneLibraryEntry(latest, false))
			}
		}
	}
	st.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool {
		if out[i].Category != out[j].Category {
			return out[i].Category < out[j].Category
		}
		return out[i].Slug < out[j].Slug
	})
	return out
}

func (st *orgLibraryStore) listVersions(cat LibraryCategory, slug string) ([]OrgLibraryEntry, error) {
	st.mu.RLock()
	byCat := st.items[cat]
	if byCat == nil {
		st.mu.RUnlock()
		return nil, ErrLibraryNotFound
	}
	bySlug := byCat[sanitizeLibrarySlug(slug)]
	if len(bySlug) == 0 {
		st.mu.RUnlock()
		return nil, ErrLibraryNotFound
	}
	out := make([]OrgLibraryEntry, 0, len(bySlug))
	for _, item := range bySlug {
		out = append(out, cloneLibraryEntry(item, false))
	}
	st.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool {
		return compareLibraryVersions(out[i].Version, out[j].Version) > 0
	})
	return out, nil
}

func (st *orgLibraryStore) getVersion(cat LibraryCategory, slug, version string) (OrgLibraryEntry, error) {
	st.mu.RLock()
	defer st.mu.RUnlock()

	byCat := st.items[cat]
	if byCat == nil {
		return OrgLibraryEntry{}, ErrLibraryNotFound
	}
	bySlug := byCat[sanitizeLibrarySlug(slug)]
	if len(bySlug) == 0 {
		return OrgLibraryEntry{}, ErrLibraryNotFound
	}

	var chosen *OrgLibraryEntry
	v := strings.TrimSpace(version)
	if v == "" || strings.EqualFold(v, "latest") {
		for _, item := range bySlug {
			if chosen == nil || compareLibraryVersions(item.Version, chosen.Version) > 0 {
				chosen = item
			}
		}
	} else {
		normV := strings.TrimPrefix(v, "v")
		chosen = bySlug[normV]
		if chosen == nil {
			chosen = bySlug[v]
		}
	}
	if chosen == nil {
		return OrgLibraryEntry{}, ErrLibraryNotFound
	}
	if err := VerifyLibraryEntrySHA256(*chosen); err != nil {
		return OrgLibraryEntry{}, err
	}
	return cloneLibraryEntry(chosen, true), nil
}

func (s *Server) handlePublishLibraryItem(w http.ResponseWriter, r *http.Request, sess *Session) {
	if s.cfg.RequireProtectedMain && !sess.User.Role.CanApproveMain() {
		s.recordAudit(sess.User, "library.publish", "", "", "deny", map[string]string{"reason": "lead_reviewer_required"})
		writeAPIError(w, http.StatusForbidden, "lead_reviewer_required", "publishing organization library items requires Lead-Reviewer or Admin role when RBAC governance is enabled")
		return
	}
	if !sess.User.Role.CanMutate() {
		s.recordAudit(sess.User, "library.publish", "", "", "deny", map[string]string{"reason": "read_only_role"})
		writeAPIError(w, http.StatusForbidden, "forbidden", fmt.Sprintf("role %q cannot publish library items", sess.User.Role))
		return
	}

	var req PublishLibraryItemRequest
	if err := decodeJSON(r, &req); err != nil {
		writeAPIError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	entry, err := s.library.publish(req, sess.User.Username)
	if err != nil {
		if errors.Is(err, ErrLibraryVersionExists) {
			writeAPIError(w, http.StatusConflict, "library_version_immutable", err.Error())
			return
		}
		if errors.Is(err, ErrLibraryIntegrityMismatch) {
			writeAPIError(w, http.StatusBadRequest, "sha256_mismatch", err.Error())
			return
		}
		writeAPIError(w, http.StatusBadRequest, "invalid_library_item", err.Error())
		return
	}
	s.recordAudit(sess.User, "library.publish", "", fmt.Sprintf("%s/%s@%s", entry.Category, entry.Slug, entry.Version), "allow", map[string]string{
		"sha256": entry.SHA256,
	})
	writeJSON(w, http.StatusCreated, entry)
}

func (s *Server) handleListLibraryItems(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.authorizeUserOrCI(w, r, "library:read", true); !ok {
		return
	}
	cat := LibraryCategory(strings.TrimSpace(r.URL.Query().Get("category")))
	if cat != "" && !cat.IsValid() {
		writeAPIError(w, http.StatusBadRequest, "invalid_category", fmt.Sprintf("unsupported library category %q", cat))
		return
	}
	items := s.library.listLatest(cat)
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleListLibraryItemVersions(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.authorizeUserOrCI(w, r, "library:read", true); !ok {
		return
	}
	cat := LibraryCategory(strings.TrimSpace(r.PathValue("category")))
	if !cat.IsValid() {
		writeAPIError(w, http.StatusBadRequest, "invalid_category", fmt.Sprintf("unsupported library category %q", cat))
		return
	}
	versions, err := s.library.listVersions(cat, r.PathValue("slug"))
	if errors.Is(err, ErrLibraryNotFound) {
		writeAPIError(w, http.StatusNotFound, "not_found", err.Error())
		return
	}
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "library_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"versions": versions})
}

func (s *Server) handleGetLibraryItemVersion(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.authorizeUserOrCI(w, r, "library:read", true); !ok {
		return
	}
	cat := LibraryCategory(strings.TrimSpace(r.PathValue("category")))
	if !cat.IsValid() {
		writeAPIError(w, http.StatusBadRequest, "invalid_category", fmt.Sprintf("unsupported library category %q", cat))
		return
	}
	entry, err := s.library.getVersion(cat, r.PathValue("slug"), r.PathValue("version"))
	if errors.Is(err, ErrLibraryNotFound) {
		writeAPIError(w, http.StatusNotFound, "not_found", err.Error())
		return
	}
	if errors.Is(err, ErrLibraryIntegrityMismatch) {
		writeAPIError(w, http.StatusConflict, "library_integrity_mismatch", err.Error())
		return
	}
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "library_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, entry)
}

// Client methods for Centrally Versioned Org Libraries (#158).

// PublishLibraryItem publishes a new immutable versioned item to the server's org library.
func (c *Client) PublishLibraryItem(ctx context.Context, req PublishLibraryItemRequest) (*OrgLibraryEntry, error) {
	var out OrgLibraryEntry
	if err := c.doJSON(ctx, http.MethodPost, "/api/v1/library/items", req, &out, true); err != nil {
		return nil, err
	}
	return &out, nil
}

// ListLibraryItems lists the latest version summary of each item in the org library (optionally filtered by category).
func (c *Client) ListLibraryItems(ctx context.Context, category LibraryCategory) ([]OrgLibraryEntry, error) {
	path := "/api/v1/library/items"
	if category != "" {
		path += "?category=" + url.QueryEscape(string(category))
	}
	var resp struct {
		Items []OrgLibraryEntry `json:"items"`
	}
	if err := c.doJSON(ctx, http.MethodGet, path, nil, &resp, true); err != nil {
		return nil, err
	}
	return resp.Items, nil
}

// GetLibraryItem fetches either "latest" or a pinned version and verifies its SHA-256 content digest client-side.
func (c *Client) GetLibraryItem(ctx context.Context, category LibraryCategory, slug, version string) (*OrgLibraryEntry, error) {
	if strings.TrimSpace(version) == "" {
		version = "latest"
	}
	path := fmt.Sprintf("/api/v1/library/items/%s/%s/versions/%s",
		url.PathEscape(string(category)),
		url.PathEscape(slug),
		url.PathEscape(version),
	)
	var out OrgLibraryEntry
	if err := c.doJSON(ctx, http.MethodGet, path, nil, &out, true); err != nil {
		return nil, err
	}
	if err := VerifyLibraryEntrySHA256(out); err != nil {
		return nil, err
	}
	return &out, nil
}
