package main

import (
	"errors"
	"fmt"
	"html"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/NullPunktsystems/Gongjang-core/pkg/license"
)

func (s *Server) isAdminEmail(email string) bool {
	if len(s.adminEmails) == 0 {
		return false
	}
	_, ok := s.adminEmails[normalizeEmail(email)]
	return ok
}

func (s *Server) requireAdmin(w http.ResponseWriter, r *http.Request) (*User, bool) {
	if r.Method == http.MethodPost || r.Method == http.MethodDelete || r.Method == http.MethodPatch {
		if !s.checkCSRF(w, r) {
			return nil, false
		}
	}
	u, sess, _, err := s.authenticateWebSessionFull(r)
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthenticated"})
		return nil, false
	}
	if !s.isAdminEmail(u.Email) {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "admin_access_required"})
		return nil, false
	}
	if _, ok := s.enforceMFAPolicy(w, r, u, sess); !ok {
		return nil, false
	}
	return u, true
}

func (s *Server) handleAdminListUsers(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	users, err := s.store.ListAdminUsers(r.Context(), r.URL.Query().Get("q"), s.now())
	if err != nil {
		s.logger().Error("admin list users failed", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal_error"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"users": users})
}

type adminGrantGiftRequest struct {
	AppID        string `json:"app_id"`
	Tier         string `json:"tier"`
	DurationDays int    `json:"duration_days"`
	Infinite     bool   `json:"infinite"`
	Message      string `json:"message"`
	SendEmail    bool   `json:"send_email"`
}

func (s *Server) handleAdminGrantGift(w http.ResponseWriter, r *http.Request) {
	adminUser, ok := s.requireAdmin(w, r)
	if !ok {
		return
	}
	targetID := strings.TrimSpace(r.PathValue("id"))
	if targetID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "missing_user_id"})
		return
	}
	var req adminGrantGiftRequest
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_json"})
		return
	}
	tier := strings.TrimSpace(req.Tier)
	if tier != license.TierPro && tier != license.TierEnterprise {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_tier"})
		return
	}
	if utf8.RuneCountInString(req.Message) > license.MaxGiftMessageRunes {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "message_too_long"})
		return
	}
	if !req.Infinite && (req.DurationDays < 1 || req.DurationDays > 3650) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_duration_days"})
		return
	}

	gift, ent, err := s.store.GrantLicenseGift(r.Context(), adminUser, targetID, req.AppID, tier, req.Message, req.DurationDays, req.Infinite, s.now())
	if errors.Is(err, ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "user_not_found"})
		return
	}
	if err != nil {
		s.logger().Error("admin grant gift failed", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal_error"})
		return
	}

	if req.SendEmail && s.mailer != nil {
		if targetUser, uErr := s.store.GetUserByID(r.Context(), targetID); uErr == nil && targetUser != nil && targetUser.Email != "" {
			portalURL := strings.TrimRight(s.cfg.PortalBaseURL, "/") + "/account.html"
			summary := fmt.Sprintf("+%d days %s", gift.DurationDays, strings.ToUpper(gift.Tier))
			if gift.Infinite {
				summary = "Infinite " + strings.ToUpper(gift.Tier) + " Access"
			}
			bodyText := "You have received a Nullpunkt license gift (" + summary + ").\n\n"
			if gift.Message != "" {
				bodyText += "Message: " + gift.Message + "\n\n"
			}
			bodyText += "Sign in or refresh your desktop app to activate: " + portalURL + "\n"
			_ = s.mailer.Send(r.Context(), MailMessage{
				ToEmail:     targetUser.Email,
				Subject:     "You received a Nullpunkt license gift (" + summary + ")",
				TextContent: bodyText,
				HTMLContent: `<p>You have received a Nullpunkt license gift (<strong>` + html.EscapeString(summary) + `</strong>).</p><p>` + html.EscapeString(gift.Message) + `</p><p><a href="` + html.EscapeString(portalURL) + `">Open Account Portal</a></p>`,
				ActionURL:   portalURL,
			})
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":          true,
		"gift":        gift,
		"entitlement": ent,
	})
}

func (s *Server) handleAdminRevokeEntitlement(w http.ResponseWriter, r *http.Request) {
	adminUser, ok := s.requireAdmin(w, r)
	if !ok {
		return
	}
	targetID := strings.TrimSpace(r.PathValue("id"))
	if targetID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "missing_user_id"})
		return
	}
	appID := strings.TrimSpace(r.URL.Query().Get("app_id"))
	if err := s.store.RevokeAccountEntitlement(r.Context(), adminUser, targetID, appID, s.now()); err != nil {
		if errors.Is(err, ErrNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "entitlement_not_found"})
			return
		}
		s.logger().Error("admin revoke entitlement failed", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal_error"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"revoked": true})
}

func (s *Server) handleAdminAuditLog(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	entries, err := s.store.ListAdminAuditLog(r.Context(), 100)
	if err != nil {
		s.logger().Error("admin audit log failed", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal_error"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"audit": entries})
}

func (s *Server) handleAckGift(w http.ResponseWriter, r *http.Request) {
	giftID := strings.TrimSpace(r.PathValue("id"))
	if giftID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "missing_gift_id"})
		return
	}

	var user *User
	// Accept desktop Bearer refresh token OR web np_session cookie (with CSRF guard).
	if auth := strings.TrimSpace(r.Header.Get("Authorization")); auth != "" {
		tok, ok := extractBearerOrBodyToken(w, r)
		if !ok {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid_token"})
			return
		}
		u, err := s.store.LookupSessionUser(r.Context(), tok, "desktop_refresh", s.now())
		if err != nil {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid_refresh_token"})
			return
		}
		user = u
	} else {
		if !s.checkCSRF(w, r) {
			return
		}
		u, sess, _, err := s.authenticateWebSessionFull(r)
		if err != nil {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthenticated"})
			return
		}
		if _, ok := s.enforceMFANotPending(w, r, u, sess); !ok {
			return
		}
		user = u
	}

	if err := s.store.AckGift(r.Context(), user.ID, giftID, s.now()); err != nil {
		if errors.Is(err, ErrNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "gift_not_found"})
			return
		}
		if errors.Is(err, ErrForbidden) {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "forbidden"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal_error"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "acknowledged": true})
}
