package main

import (
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/NullPunktsystems/Gongjang-core/pkg/license"
)

func (s *Server) handleGetMe(w http.ResponseWriter, r *http.Request) {
	u, sess, _, err := s.authenticateWebSessionFull(r)
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthenticated"})
		return
	}
	now := s.now()
	pol, err := s.evaluateMFAPolicy(r.Context(), u, sess)
	if err != nil {
		s.logger().Error("evaluate mfa policy failed", "user_id", u.ID, "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal_error"})
		return
	}
	isOrgAdmin, err := s.store.IsEnterpriseOrgAdmin(r.Context(), u.ID)
	if err != nil {
		s.logger().Error("check org admin failed", "user_id", u.ID, "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal_error"})
		return
	}
	providers, _ := s.store.ListUserProviders(r.Context(), u.ID)

	userObj := map[string]string{
		"id":             u.ID,
		"email":          u.Email,
		"login_handle":   u.LoginHandle,
		"name":           u.Name,
		"account_status": u.AccountStatus,
		"created_at":     u.CreatedAt,
	}

	// Fail closed when 2FA step-up is pending: zero secrets, zero .nplic, zero org/seat exposure.
	if pol.MFAPending {
		writeJSON(w, http.StatusOK, map[string]any{
			"user":         userObj,
			"is_admin":     s.isAdminEmail(u.Email),
			"portal_only":  isOrgAdmin,
			"security":     pol,
			"providers":    providers,
			"entitlement":  map[string]any{"status": "mfa_pending", "tier": "", "license_nplic": ""},
			"entitlements": []any{},
			"organization": nil,
		})
		return
	}

	var orgResp *Organization
	if org, orgErr := s.store.GetUserOrganization(r.Context(), u.ID); orgErr == nil && org != nil {
		orgResp = org
	}

	// Fail closed when policy requires 2FA enrollment before accessing licenses or org seats.
	if pol.MFAEnrollmentRequired {
		if orgResp != nil {
			orgCopy := *orgResp
			orgCopy.Seats = nil
			orgResp = &orgCopy
		}
		entStatus := "mfa_enrollment_required"
		entTier := ""
		if isOrgAdmin {
			entStatus = "portal_only"
			entTier = "org_admin"
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"user":         userObj,
			"is_admin":     s.isAdminEmail(u.Email),
			"portal_only":  isOrgAdmin,
			"security":     pol,
			"providers":    providers,
			"entitlement":  map[string]any{"status": entStatus, "tier": entTier, "license_nplic": ""},
			"entitlements": []any{},
			"organization": orgResp,
		})
		return
	}

	// Enterprise Org Admin accounts are strictly Portal & Billing only (0 seats consumed, no .nplic).
	if isOrgAdmin {
		orgID := ""
		if orgResp != nil {
			orgID = orgResp.ID
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"user":        userObj,
			"is_admin":    s.isAdminEmail(u.Email),
			"portal_only": true,
			"security":    pol,
			"providers":   providers,
			"entitlement": map[string]any{
				"app_id":        license.BundleStandard,
				"tier":          "org_admin",
				"status":        "portal_only",
				"license_nplic": "",
			},
			"entitlements": []any{},
			"payment_grace": map[string]any{
				"active": false, "grace_until": "", "days_remaining": 0, "update_payment_url": "",
			},
			"student": map[string]any{
				"verified": false, "uni_email": "", "expires_at": "",
				"discount_ids": map[string]string{
					"monthly": s.cfg.DiscountStudentMonthlyID,
					"annual":  s.cfg.DiscountStudentAnnualID,
				},
			},
			"organization": orgResp,
			"paddle": map[string]any{
				"custom_data": map[string]string{
					"user_id": u.ID,
					"org_id":  orgID,
				},
			},
		})
		return
	}

	reqAppID := strings.TrimSpace(r.URL.Query().Get("app_id"))
	inStd := reqAppID == "" || reqAppID == license.BundleStandard
	ent, err := s.store.ResolveUserEntitlementForApp(r.Context(), u.ID, reqAppID, inStd, now)
	if err != nil {
		s.logger().Error("resolve user entitlement failed", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal_error"})
		return
	}

	var nplic string
	if ent.Status == "active" {
		if signed, signErr := s.mintEntitlementNplic(ent, now); signErr == nil {
			nplic = signed
		}
	}

	allEnts, _ := s.store.ListUserEntitlements(r.Context(), u.ID, now)
	entList := make([]map[string]any, 0, len(allEnts))
	for i := range allEnts {
		e := allEnts[i]
		var eNplic string
		if e.Status == "active" {
			if signed, sErr := s.mintEntitlementNplic(&e, now); sErr == nil {
				eNplic = signed
			}
		}
		entList = append(entList, map[string]any{
			"app_id":                   e.AppID,
			"apps":                     e.Apps,
			"tier":                     e.Tier,
			"status":                   e.Status,
			"valid_until":              e.ValidUntil,
			"days_remaining":           e.DaysRemaining,
			"paid_months_total":        e.PaidMonthsTotal,
			"perpetual_max_build_date": e.PerpetualMaxBuildDate,
			"license_nplic":            eNplic,
		})
	}

	studentResp := map[string]any{
		"verified":   false,
		"uni_email":  "",
		"expires_at": "",
		"discount_ids": map[string]string{
			"monthly": s.cfg.DiscountStudentMonthlyID,
			"annual":  s.cfg.DiscountStudentAnnualID,
		},
	}
	if stu, stuErr := s.store.GetStudentVerification(r.Context(), u.ID, now); stuErr == nil && stu != nil {
		studentResp["verified"] = true
		studentResp["uni_email"] = stu.UniEmail
		studentResp["institution"] = stu.Institution
		studentResp["expires_at"] = stu.ExpiresAt
	}

	orgID := ent.OrgID
	if orgResp != nil && orgID == "" {
		orgID = orgResp.ID
	}

	graceResp := map[string]any{
		"active":             false,
		"grace_until":        "",
		"days_remaining":     0,
		"update_payment_url": "",
	}
	if ent.PaymentStatus == "past_due" && ent.Status == "active" && ent.GraceUntil != "" {
		graceResp["active"] = true
		graceResp["grace_until"] = ent.GraceUntil
		graceResp["days_remaining"] = ent.DaysRemaining
		graceResp["update_payment_url"] = firstNonEmpty(ent.UpdatePaymentURL, strings.TrimRight(s.cfg.PortalBaseURL, "/")+"/account.html")
	}

	var pendingGift any
	if pg, pgErr := s.store.GetPendingGift(r.Context(), u.ID, ""); pgErr == nil && pg != nil {
		pendingGift = map[string]any{
			"id":            pg.ID,
			"app_id":        pg.AppID,
			"tier":          pg.Tier,
			"duration_days": pg.DurationDays,
			"infinite":      pg.Infinite,
			"message":       pg.Message,
			"created_at":    pg.CreatedAt,
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"user":         userObj,
		"is_admin":     s.isAdminEmail(u.Email),
		"portal_only":  false,
		"security":     pol,
		"pending_gift": pendingGift,
		"providers":    providers,
		"entitlement": map[string]any{
			"app_id":                   ent.AppID,
			"apps":                     ent.Apps,
			"tier":                     ent.Tier,
			"status":                   ent.Status,
			"payment_status":           ent.PaymentStatus,
			"grace_until":              ent.GraceUntil,
			"infinite":                 ent.Infinite,
			"valid_until":              ent.ValidUntil,
			"days_remaining":           ent.DaysRemaining,
			"paid_months_total":        ent.PaidMonthsTotal,
			"perpetual_max_build_date": ent.PerpetualMaxBuildDate,
			"license_nplic":            nplic,
		},
		"entitlements":  entList,
		"payment_grace": graceResp,
		"student":       studentResp,
		"organization":  orgResp,
		"paddle": map[string]any{
			"custom_data": map[string]string{
				"user_id": u.ID,
				"org_id":  orgID,
			},
		},
	})
}

func (s *Server) handleDeleteMe(w http.ResponseWriter, r *http.Request) {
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
	if err := s.store.DeleteUser(r.Context(), u.ID); err != nil {
		s.logger().Error("delete user failed", "user_id", u.ID, "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal_error"})
		return
	}
	s.clearSessionCookie(w, r)
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true})
}

type startTrialRequest struct {
	Tier string `json:"tier"`
}

func (s *Server) handleStartTrial(w http.ResponseWriter, r *http.Request) {
	if !s.checkCSRF(w, r) {
		return
	}
	u, sess, _, err := s.authenticateWebSessionFull(r)
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthenticated"})
		return
	}
	if _, ok := s.enforceMFAPolicy(w, r, u, sess); !ok {
		return
	}
	if u.AccountStatus != "" && u.AccountStatus != "active" {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "account_inactive"})
		return
	}
	isOrgAdmin, err := s.store.IsEnterpriseOrgAdmin(r.Context(), u.ID)
	if err != nil {
		s.logger().Error("check org admin failed", "user_id", u.ID, "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal_error"})
		return
	}
	if isOrgAdmin {
		writeOrgAdminPortalOnly(w)
		return
	}
	var req startTrialRequest
	if r.Body != nil && r.ContentLength != 0 {
		if err := decodeJSONBody(w, r, &req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_json"})
			return
		}
	}
	tier := strings.TrimSpace(req.Tier)
	if tier == "" {
		tier = license.TierTrialPro
	}
	if tier != license.TierTrialPro && tier != license.TierTrialEnt {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_trial_tier"})
		return
	}

	now := s.now()
	tr, err := s.store.StartTrial(r.Context(), u.ID, tier, now)
	if errors.Is(err, ErrTrialAlreadyUsed) {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "trial_already_used"})
		return
	}
	if err != nil {
		s.logger().Error("start trial failed", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal_error"})
		return
	}

	ent, err := s.store.ResolveUserEntitlement(r.Context(), u.ID, now)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal_error"})
		return
	}
	nplic, err := s.mintEntitlementNplic(ent, now)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal_error"})
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"tier":           tr.Tier,
		"started_at":     tr.StartedAt,
		"valid_until":    tr.ExpiresAt,
		"days_remaining": ent.DaysRemaining,
		"license_nplic":  nplic,
	})
}

type studentVerifyRequest struct {
	UniEmail string `json:"uni_email"`
}

func (s *Server) handleStudentVerifyRequest(w http.ResponseWriter, r *http.Request) {
	if !s.checkCSRF(w, r) {
		return
	}
	if !s.checkRateLimit(w, r, s.recoverLimiter) {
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
	var req studentVerifyRequest
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_json"})
		return
	}
	institution, ok := IsAcademicEmail(req.UniEmail)
	if !ok {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{
			"error":         "unrecognized_academic_domain",
			"message":       "Academic domain was not automatically recognized. Please email nullpunkt@xenoo.dev with your student ID for manual verification.",
			"support_email": "nullpunkt@xenoo.dev",
		})
		return
	}

	uniEmail := normalizeEmail(req.UniEmail)
	token, err := s.store.CreateStudentVerifyToken(r.Context(), u.ID, uniEmail, institution, s.now())
	if err != nil {
		s.logger().Error("create student verify token failed", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal_error"})
		return
	}

	confirmURL := strings.TrimRight(s.cfg.PublicAPIBaseURL, "/") + "/api/v1/student/verify/confirm?token=" + url.QueryEscape(token)
	subject, textBody, htmlBody := buildStudentVerifyEmail(institution, confirmURL, s.cfg.PortalBaseURL)
	if err := s.mailer.Send(r.Context(), MailMessage{
		ToEmail:     uniEmail,
		Subject:     subject,
		TextContent: textBody,
		HTMLContent: htmlBody,
		ActionURL:   confirmURL,
	}); err != nil {
		s.logger().Error("send student verify mail failed", "err", err)
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "mail_delivery_failed"})
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":          true,
		"institution": institution,
	})
}

func (s *Server) handleStudentVerifyConfirm(w http.ResponseWriter, r *http.Request) {
	token := strings.TrimSpace(r.URL.Query().Get("token"))
	if token == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "missing_token"})
		return
	}
	if _, err := s.store.ConfirmStudentVerifyToken(r.Context(), token, s.now()); err != nil {
		if errors.Is(err, ErrTokenInvalid) {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid_or_expired_token"})
			return
		}
		s.logger().Error("confirm student token failed", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal_error"})
		return
	}
	http.Redirect(w, r, strings.TrimRight(s.cfg.PortalBaseURL, "/")+"/account.html?student=verified", http.StatusFound)
}

func (s *Server) requireOrgAdmin(w http.ResponseWriter, r *http.Request) (*User, *Organization, bool) {
	u, sess, _, err := s.authenticateWebSessionFull(r)
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthenticated"})
		return nil, nil, false
	}
	org, err := s.store.GetUserOrganization(r.Context(), u.ID)
	if errors.Is(err, ErrNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "organization_not_found"})
		return nil, nil, false
	}
	if err != nil {
		s.logger().Error("load user organization failed", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal_error"})
		return nil, nil, false
	}
	if org.Role != "admin" {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "admin_role_required"})
		return nil, nil, false
	}
	if _, ok := s.enforceMFAPolicy(w, r, u, sess); !ok {
		return nil, nil, false
	}
	return u, org, true
}

func (s *Server) handleListOrgSeats(w http.ResponseWriter, r *http.Request) {
	_, org, ok := s.requireOrgAdmin(w, r)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"organization_id":        org.ID,
		"name":                   org.Name,
		"slug":                   org.Slug,
		"require_2fa":            org.Require2FA,
		"blind_approval":         org.BlindApproval,
		"pending_approval_count": org.PendingApprovalCount,
		"seat_limit":             org.SeatLimit,
		"seats_used":             org.SeatsUsed,
		"seats":                  org.Seats,
	})
}

type addOrgSeatRequest struct {
	Email string `json:"email"`
}

func (s *Server) handleAddOrgSeat(w http.ResponseWriter, r *http.Request) {
	if !s.checkCSRF(w, r) {
		return
	}
	adminUser, org, ok := s.requireOrgAdmin(w, r)
	if !ok {
		return
	}
	var req addOrgSeatRequest
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_json"})
		return
	}
	seat, err := s.store.AddOrgSeat(r.Context(), org.ID, req.Email, s.now())
	if errors.Is(err, ErrSeatLimitReached) {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "seat_limit_reached"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	portalURL := strings.TrimRight(s.cfg.PortalBaseURL, "/") + "/account.html"
	subject, textBody, htmlBody := buildEnterpriseSeatEmail(org.Name, portalURL, s.cfg.PortalBaseURL)
	if mailErr := s.mailer.Send(r.Context(), MailMessage{
		ToEmail:     seat.Email,
		Subject:     subject,
		TextContent: textBody,
		HTMLContent: htmlBody,
		ActionURL:   portalURL,
	}); mailErr != nil {
		s.logger().Warn("enterprise seat invite email failed", "err", mailErr)
	}

	s.recordOrgAdminAudit(r.Context(), adminUser, org.ID, "seat.add", seat.ID, map[string]string{"email": seat.Email})
	writeJSON(w, http.StatusCreated, seat)
}

func (s *Server) handleDeleteOrgSeat(w http.ResponseWriter, r *http.Request) {
	if !s.checkCSRF(w, r) {
		return
	}
	adminUser, org, ok := s.requireOrgAdmin(w, r)
	if !ok {
		return
	}
	seatID := strings.TrimSpace(r.PathValue("id"))
	email := strings.TrimSpace(r.URL.Query().Get("email"))
	if seatID == "" && email == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "missing_seat_id_or_email"})
		return
	}
	if err := s.store.RemoveOrgSeat(r.Context(), org.ID, seatID, email); err != nil {
		if errors.Is(err, ErrNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "seat_not_found"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal_error"})
		return
	}
	target := seatID
	if target == "" {
		target = email
	}
	s.recordOrgAdminAudit(r.Context(), adminUser, org.ID, "seat.remove", target, nil)
	writeJSON(w, http.StatusOK, map[string]any{"removed": true})
}
