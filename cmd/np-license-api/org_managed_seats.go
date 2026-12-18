package main

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
)

type orgSettingsRequest struct {
	Require2FA    *bool   `json:"require_2fa"`
	BlindApproval *bool   `json:"blind_approval"`
	Name          *string `json:"name"`
	Slug          *string `json:"slug"`
}

func (s *Server) handleUpdateOrgSettings(w http.ResponseWriter, r *http.Request) {
	if !s.checkCSRF(w, r) {
		return
	}
	adminUser, org, ok := s.requireOrgAdmin(w, r)
	if !ok {
		return
	}
	var req orgSettingsRequest
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_json"})
		return
	}
	updated, err := s.store.UpdateOrgSettings(r.Context(), org.ID, req.Name, req.Slug, req.Require2FA, req.BlindApproval, s.now())
	if errors.Is(err, ErrOrgSlugImmutable) {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "org_slug_immutable"})
		return
	}
	if errors.Is(err, ErrOrgSlugTaken) {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "org_slug_taken"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	s.recordOrgAdminAudit(r.Context(), adminUser, updated.ID, "org.settings_update", updated.Slug, nil)
	writeJSON(w, http.StatusOK, map[string]any{
		"organization_id": updated.ID,
		"name":            updated.Name,
		"slug":            updated.Slug,
		"require_2fa":     updated.Require2FA,
		"blind_approval":  updated.BlindApproval,
	})
}

type createManagedSeatsRequest struct {
	Usernames []string `json:"usernames"`
	TTLHours  int      `json:"ttl_hours"`
}

func (s *Server) handleCreateManagedSeats(w http.ResponseWriter, r *http.Request) {
	if !s.checkCSRF(w, r) {
		return
	}
	adminUser, org, ok := s.requireOrgAdmin(w, r)
	if !ok {
		return
	}
	var req createManagedSeatsRequest
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_json"})
		return
	}
	if len(req.Usernames) < 1 || len(req.Usernames) > 20 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "usernames_count_must_be_1_to_20"})
		return
	}
	ttlHours := req.TTLHours
	if ttlHours == 0 {
		ttlHours = 48
	}
	if ttlHours < 24 || ttlHours > 72 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "ttl_hours_must_be_24_to_72"})
		return
	}

	seen := make(map[string]struct{}, len(req.Usernames))
	cleaned := make([]string, 0, len(req.Usernames))
	for _, raw := range req.Usernames {
		u := strings.ToLower(strings.TrimSpace(raw))
		if !isValidManagedUsername(u) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_username", "username": raw})
			return
		}
		if _, dup := seen[u]; dup {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "duplicate_username_in_batch", "username": u})
			return
		}
		seen[u] = struct{}{}
		cleaned = append(cleaned, u)
	}

	seats, used, limit, err := s.store.BatchCreateManagedSeats(r.Context(), org.ID, s.cfg.PortalBaseURL, cleaned, ttlHours, s.now())
	if errors.Is(err, ErrSeatLimitReached) {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "seat_limit_reached"})
		return
	}
	if errors.Is(err, ErrHandleTaken) {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "handle_already_exists"})
		return
	}
	if err != nil {
		s.logger().Error("batch create managed seats failed", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal_error"})
		return
	}

	s.recordOrgAdminAudit(r.Context(), adminUser, org.ID, "managed_seat.batch_create", "", map[string]string{"count": strings.Join(cleaned, ",")})
	writeJSON(w, http.StatusCreated, map[string]any{
		"seats":      seats,
		"seats_used": used,
		"seat_limit": limit,
	})
}

func (s *Server) handleApproveOrgSeat(w http.ResponseWriter, r *http.Request) {
	if !s.checkCSRF(w, r) {
		return
	}
	adminUser, org, ok := s.requireOrgAdmin(w, r)
	if !ok {
		return
	}
	seatID := strings.TrimSpace(r.PathValue("id"))
	if seatID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "missing_seat_id"})
		return
	}
	if err := s.store.ApproveOrgSeat(r.Context(), org.ID, seatID, s.now()); err != nil {
		if errors.Is(err, ErrNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "seat_not_found"})
			return
		}
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		return
	}
	s.recordOrgAdminAudit(r.Context(), adminUser, org.ID, "managed_seat.approve", seatID, nil)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"seat_id": seatID,
		"status":  "active",
	})
}

func (s *Server) handleApproveAllOrgSeats(w http.ResponseWriter, r *http.Request) {
	if !s.checkCSRF(w, r) {
		return
	}
	adminUser, org, ok := s.requireOrgAdmin(w, r)
	if !ok {
		return
	}
	n, err := s.store.ApproveAllOrgSeats(r.Context(), org.ID, s.now())
	if err != nil {
		s.logger().Error("approve all org seats failed", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal_error"})
		return
	}
	s.recordOrgAdminAudit(r.Context(), adminUser, org.ID, "managed_seat.approve_all", "", map[string]string{"approved_count": fmt.Sprintf("%d", n)})
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":             true,
		"approved_count": n,
	})
}

type resetSeatAccessRequest struct {
	TTLHours *int  `json:"ttl_hours"`
	ResetMFA *bool `json:"reset_mfa"`
}

func (s *Server) handleResetOrgSeatAccess(w http.ResponseWriter, r *http.Request) {
	if !s.checkCSRF(w, r) {
		return
	}
	adminUser, org, ok := s.requireOrgAdmin(w, r)
	if !ok {
		return
	}
	seatID := strings.TrimSpace(r.PathValue("id"))
	if seatID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "missing_seat_id"})
		return
	}
	var req resetSeatAccessRequest
	if r.Body != nil && r.ContentLength != 0 {
		if err := decodeJSONBody(w, r, &req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_json"})
			return
		}
	}
	ttlHours := 24
	if req.TTLHours != nil {
		ttlHours = *req.TTLHours
	}
	if ttlHours < 24 {
		ttlHours = 24
	}
	if ttlHours > 72 {
		ttlHours = 72
	}
	resetMFA := true
	if req.ResetMFA != nil {
		resetMFA = *req.ResetMFA
	}

	res, err := s.store.ResetOrgSeatAccess(r.Context(), org.ID, seatID, s.cfg.PortalBaseURL, ttlHours, resetMFA, s.now())
	if errors.Is(err, ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "seat_not_found"})
		return
	}
	if err != nil {
		s.logger().Error("reset org seat access failed", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal_error"})
		return
	}
	s.recordOrgAdminAudit(r.Context(), adminUser, org.ID, "managed_seat.reset_access", seatID, map[string]string{"reset_mfa": fmt.Sprintf("%t", resetMFA)})
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":           true,
		"seat_id":      res.SeatID,
		"login_handle": res.LoginHandle,
		"status":       res.Status,
		"setup_token":  res.SetupToken,
		"setup_url":    res.SetupURL,
		"expires_at":   res.ExpiresAt,
	})
}
