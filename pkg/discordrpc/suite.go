package discordrpc

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	defaultSuitePollInterval = 2 * time.Second
	defaultSuiteStaleAfter   = 30 * time.Second
)

// SuiteConfig enables automatic multi-app Discord Rich Presence coordination
// across simultaneously running Nullpunkt applications.
type SuiteConfig struct {
	// AppName identifies this application (e.g., "Aperture", "Trace").
	AppName string

	// SuiteClientID is the Discord application ID used when 2+ distinct apps run
	// simultaneously. Defaults to AppIDNullpunktSuite.
	SuiteClientID string

	// PresenceDir overrides the peer coordination directory.
	// Defaults to $XDG_RUNTIME_DIR/nullpunkt/discord-presence (fallback /tmp/nullpunkt-discord-presence).
	PresenceDir string

	// PollInterval controls how often peer records are refreshed and scanned. Defaults to 2s.
	PollInterval time.Duration

	// StaleAfter controls the maximum age of a peer record before it is pruned. Defaults to 30s.
	StaleAfter time.Duration

	// PID overrides os.Getpid() for deterministic multi-instance testing.
	PID int

	// IsPIDAlive overrides OS process liveness checks for deterministic testing.
	IsPIDAlive func(pid int) bool
}

type peerRecord struct {
	PID             int    `json:"pid"`
	AppName         string `json:"app_name"`
	Project         string `json:"project,omitempty"`
	ActivitySummary string `json:"activity_summary,omitempty"`
	StartedAt       int64  `json:"started_at,omitempty"`
	UpdatedAt       int64  `json:"updated_at"`
}

type suiteState struct {
	enabled        bool
	appName        string
	suiteClientID  string
	presenceDir    string
	pollInterval   time.Duration
	staleAfter     time.Duration
	pid            int
	startedAt      int64
	isPIDAlive     func(int) bool
	peerFilePath   string
	peerFileExists bool
}

type suiteDecision struct {
	shouldConnect bool
	suiteMode     bool
	clientID      string
	activity      Activity
	hasActivity   bool
}

func newSuiteState(cfg *SuiteConfig, overridePresenceDir string) *suiteState {
	if cfg == nil || strings.TrimSpace(cfg.AppName) == "" {
		return nil
	}

	appName := strings.TrimSpace(cfg.AppName)
	suiteID := strings.TrimSpace(cfg.SuiteClientID)
	if suiteID == "" {
		suiteID = AppIDNullpunktSuite
	}

	dir := strings.TrimSpace(overridePresenceDir)
	if dir == "" {
		dir = strings.TrimSpace(cfg.PresenceDir)
	}
	if dir == "" {
		dir = defaultPresenceDir()
	}

	pollInterval := cfg.PollInterval
	if pollInterval <= 0 {
		pollInterval = defaultSuitePollInterval
	}

	staleAfter := cfg.StaleAfter
	if staleAfter <= 0 {
		staleAfter = defaultSuiteStaleAfter
	}

	pid := cfg.PID
	if pid <= 0 {
		pid = os.Getpid()
	}

	aliveFn := cfg.IsPIDAlive
	if aliveFn == nil {
		aliveFn = isProcessAlive
	}

	fileName := strconv.Itoa(pid) + "-" + sanitizeAppFileToken(appName) + ".json"
	return &suiteState{
		enabled:       true,
		appName:       appName,
		suiteClientID: suiteID,
		presenceDir:   dir,
		pollInterval:  pollInterval,
		staleAfter:    staleAfter,
		pid:           pid,
		startedAt:     time.Now().Unix(),
		isPIDAlive:    aliveFn,
		peerFilePath:  filepath.Join(dir, fileName),
	}
}

func defaultPresenceDir() string {
	if xdg := os.Getenv("XDG_RUNTIME_DIR"); xdg != "" {
		return filepath.Join(xdg, "nullpunkt", "discord-presence")
	}
	return filepath.Join(os.TempDir(), "nullpunkt-discord-presence")
}

func sanitizeAppFileToken(name string) string {
	var b strings.Builder
	b.Grow(len(name))
	for _, r := range strings.ToLower(name) {
		isAlphaNum := (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9')
		if isAlphaNum || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	if b.Len() == 0 {
		return "app"
	}
	return b.String()
}

func (s *suiteState) writeSelf(act Activity, hasActivity bool, now time.Time) {
	if s == nil {
		return
	}
	if err := os.MkdirAll(s.presenceDir, 0o700); err != nil {
		return
	}

	startedAt := s.startedAt
	if hasActivity && act.Timestamps != nil && act.Timestamps.Start > 0 {
		startedAt = act.Timestamps.Start
	}

	summary := act.Details
	if summary == "" {
		summary = act.State
	}

	rec := peerRecord{
		PID:             s.pid,
		AppName:         s.appName,
		Project:         strings.TrimSpace(act.Project),
		ActivitySummary: strings.TrimSpace(summary),
		StartedAt:       startedAt,
		UpdatedAt:       now.Unix(),
	}

	data, err := json.Marshal(rec)
	if err != nil {
		return
	}

	tmp, err := os.CreateTemp(s.presenceDir, ".peer-*.tmp")
	if err != nil {
		return
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return
	}
	if err := os.Rename(tmpPath, s.peerFilePath); err != nil {
		_ = os.Remove(tmpPath)
		return
	}
	s.peerFileExists = true
}

func (s *suiteState) removeSelf() {
	if s == nil || !s.peerFileExists {
		return
	}
	_ = os.Remove(s.peerFilePath)
	s.peerFileExists = false
}

func (s *suiteState) scanPeers(now time.Time) []peerRecord {
	entries, err := os.ReadDir(s.presenceDir)
	if err != nil {
		return []peerRecord{}
	}

	peers := make([]peerRecord, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		fullPath := filepath.Join(s.presenceDir, entry.Name())
		raw, err := os.ReadFile(fullPath)
		if err != nil {
			continue
		}

		var rec peerRecord
		if err := json.Unmarshal(raw, &rec); err != nil {
			_ = os.Remove(fullPath)
			continue
		}

		isSelf := rec.PID == s.pid && rec.AppName == s.appName
		isInvalid := rec.PID <= 0 || strings.TrimSpace(rec.AppName) == ""
		isStale := now.Sub(time.Unix(rec.UpdatedAt, 0)) > s.staleAfter
		isDead := !isSelf && !s.isPIDAlive(rec.PID)

		if isInvalid || isStale || isDead {
			_ = os.Remove(fullPath)
			continue
		}
		peers = append(peers, rec)
	}
	return peers
}

func (s *suiteState) evaluate(soloClientID string, soloAct Activity, hasSoloAct bool, now time.Time) suiteDecision {
	s.writeSelf(soloAct, hasSoloAct, now)
	peers := s.scanPeers(now)

	// Ensure self is always represented even if filesystem read raced.
	foundSelf := false
	for _, p := range peers {
		if p.PID == s.pid && p.AppName == s.appName {
			foundSelf = true
			break
		}
	}
	if !foundSelf {
		peers = append(peers, peerRecord{
			PID:             s.pid,
			AppName:         s.appName,
			Project:         strings.TrimSpace(soloAct.Project),
			ActivitySummary: strings.TrimSpace(soloAct.Details),
			StartedAt:       s.startedAt,
			UpdatedAt:       now.Unix(),
		})
	}

	distinctSet := make(map[string]struct{}, len(peers))
	for _, p := range peers {
		distinctSet[p.AppName] = struct{}{}
	}
	if len(distinctSet) <= 1 {
		return suiteDecision{
			shouldConnect: true,
			suiteMode:     false,
			clientID:      soloClientID,
			activity:      soloAct,
			hasActivity:   hasSoloAct,
		}
	}

	// Deterministic leader election: lowest PID, tie-broken by AppName.
	leader := peers[0]
	for _, p := range peers[1:] {
		if p.PID < leader.PID || (p.PID == leader.PID && p.AppName < leader.AppName) {
			leader = p
		}
	}
	if leader.PID != s.pid || leader.AppName != s.appName {
		return suiteDecision{
			shouldConnect: false,
			suiteMode:     true,
		}
	}

	appNames := make([]string, 0, len(distinctSet))
	for name := range distinctSet {
		appNames = append(appNames, name)
	}
	sort.Strings(appNames)

	summaryByApp := make(map[string]string, len(appNames))
	var earliestStart int64
	for _, p := range peers {
		if p.StartedAt > 0 && (earliestStart == 0 || p.StartedAt < earliestStart) {
			earliestStart = p.StartedAt
		}
		label := p.Project
		if label == "" {
			label = p.ActivitySummary
		}
		if label != "" && summaryByApp[p.AppName] == "" {
			summaryByApp[p.AppName] = label
		}
	}

	parts := make([]string, 0, len(appNames))
	for _, name := range appNames {
		if label := summaryByApp[name]; label != "" {
			parts = append(parts, name+": "+label)
		}
	}

	suiteAct := Activity{
		Details: "Using " + strings.Join(appNames, ", "),
		State:   strings.Join(parts, " · "),
	}
	if earliestStart > 0 {
		suiteAct.Timestamps = &Timestamps{Start: earliestStart}
	}

	return suiteDecision{
		shouldConnect: true,
		suiteMode:     true,
		clientID:      s.suiteClientID,
		activity:      normalizeActivity(suiteAct),
		hasActivity:   true,
	}
}
