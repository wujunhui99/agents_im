package mail

import (
	"context"
	"net/http"
	"strings"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/ctxuser"
	"github.com/wujunhui99/agents_im/pkg/publicid"
	"github.com/wujunhui99/agents_im/pkg/response"
	orgpb "github.com/wujunhui99/agents_im_protocol/org/v1"
	"github.com/zeromicro/go-zero/rest/pathvar"
)

// canonicalOrganization verifies that accountID is an active member of the
// requested organization through the organizations domain and returns the
// organization's canonical public id (org_...). The client-supplied org id is
// never trusted as authorization, and legacy numeric ids are normalized to the
// public id persisted on mailboxes.
func (s *ServiceContext) canonicalOrganization(ctx context.Context, accountID, rawOrgID string) (string, error) {
	rawOrgID = strings.TrimSpace(rawOrgID)
	if rawOrgID == "" {
		return "", apperror.InvalidArgumentField("org_id is required", "org_id")
	}
	if s == nil || s.Organizations == nil {
		return "", apperror.ServiceUnavailable("organizations service is unavailable")
	}
	resp, err := s.Organizations.GetOrganization(ctx, &orgpb.GetOrganizationRequest{
		OrgId:              rawOrgID,
		RequesterAccountId: accountID,
	})
	if err != nil {
		return "", identityError(err)
	}
	if resp == nil || resp.GetOrganization() == nil {
		return "", apperror.ServiceUnavailable("organizations service returned an invalid response")
	}
	org := resp.GetOrganization()
	publicOrgID := strings.TrimSpace(org.GetPublicOrgId())
	if publicOrgID == "" {
		publicOrgID = strings.TrimSpace(org.GetOrgId())
	}
	kind, parseErr := publicid.Parse(publicOrgID)
	if parseErr != nil || kind != publicid.KindOrg {
		return "", apperror.ServiceUnavailable("organizations service returned an invalid organization id")
	}
	return publicOrgID, nil
}

func humanAccountID(ctx context.Context) (string, error) {
	accountID, err := ctxuser.UserID(ctx)
	if err != nil {
		return "", err
	}
	accountID = strings.TrimSpace(accountID)
	if accountID == "" {
		return "", apperror.Unauthenticated("authentication required")
	}
	return accountID, nil
}

// ListOrganizationMailboxesHandler proxies GET
// /internal/organizations/{org_id}/mailboxes after verifying that the
// authenticated human is an active member of the organization. A paired Agent
// is not required to view shared organization mailboxes.
func ListOrganizationMailboxesHandler(svcCtx *ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		if _, err := svcCtx.currentHuman(ctx); err != nil {
			writeHandlerError(w, r, err)
			return
		}
		accountID, err := humanAccountID(ctx)
		if err != nil {
			writeHandlerError(w, r, err)
			return
		}
		orgID, err := svcCtx.canonicalOrganization(ctx, accountID, pathvar.Vars(r)["org_id"])
		if err != nil {
			writeHandlerError(w, r, err)
			return
		}
		data, err := svcCtx.Mailbox.ListOrganizationMailboxes(ctx, orgID)
		if err != nil {
			writeHandlerError(w, r, err)
			return
		}
		response.WriteOK(w, data)
	}
}

// ListOrganizationMessagesHandler proxies one read-only inbox page of a shared
// organization mailbox after verifying active membership.
func ListOrganizationMessagesHandler(svcCtx *ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		vars := pathvar.Vars(r)
		mailboxID := strings.TrimSpace(vars["mailbox_id"])
		if mailboxID == "" {
			writeHandlerError(w, r, apperror.InvalidArgumentField("mailbox_id is required", "mailbox_id"))
			return
		}
		query := r.URL.Query()
		limit, err := parseInboxLimit(query.Get("limit"))
		if err != nil {
			writeHandlerError(w, r, err)
			return
		}
		unreadOnly, err := parseUnreadOnly(query.Get("unread_only"))
		if err != nil {
			writeHandlerError(w, r, err)
			return
		}
		cursor := query.Get("cursor")

		ctx := r.Context()
		if _, err := svcCtx.currentHuman(ctx); err != nil {
			writeHandlerError(w, r, err)
			return
		}
		accountID, err := humanAccountID(ctx)
		if err != nil {
			writeHandlerError(w, r, err)
			return
		}
		orgID, err := svcCtx.canonicalOrganization(ctx, accountID, vars["org_id"])
		if err != nil {
			writeHandlerError(w, r, err)
			return
		}
		data, err := svcCtx.Mailbox.ListOrganizationInbox(ctx, orgID, mailboxID, limit, cursor, unreadOnly)
		if err != nil {
			writeHandlerError(w, r, err)
			return
		}
		response.WriteOK(w, data)
	}
}

// GetOrganizationMessageHandler proxies a non-mutating read of one message in a
// shared organization mailbox after verifying active membership.
func GetOrganizationMessageHandler(svcCtx *ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		vars := pathvar.Vars(r)
		mailboxID := strings.TrimSpace(vars["mailbox_id"])
		messageID := strings.TrimSpace(vars["message_id"])
		if mailboxID == "" {
			writeHandlerError(w, r, apperror.InvalidArgumentField("mailbox_id is required", "mailbox_id"))
			return
		}
		if messageID == "" {
			writeHandlerError(w, r, apperror.InvalidArgumentField("message_id is required", "message_id"))
			return
		}
		ctx := r.Context()
		if _, err := svcCtx.currentHuman(ctx); err != nil {
			writeHandlerError(w, r, err)
			return
		}
		accountID, err := humanAccountID(ctx)
		if err != nil {
			writeHandlerError(w, r, err)
			return
		}
		orgID, err := svcCtx.canonicalOrganization(ctx, accountID, vars["org_id"])
		if err != nil {
			writeHandlerError(w, r, err)
			return
		}
		data, err := svcCtx.Mailbox.GetOrganizationMessage(ctx, orgID, mailboxID, messageID)
		if err != nil {
			writeHandlerError(w, r, err)
			return
		}
		response.WriteOK(w, data)
	}
}

// AssignMailboxOrganizationHandler assigns one of the verified paired Agent's
// mailboxes to an organization. The human must be an active member of the
// organization; Agent ownership comes from server-side pairing, never from the
// client-supplied agent_id or org_id alone.
func AssignMailboxOrganizationHandler(svcCtx *ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			OrgID string `json:"org_id"`
		}
		if err := decodeJSONBody(w, r, &req); err != nil {
			writeHandlerError(w, r, err)
			return
		}
		vars := pathvar.Vars(r)
		mailboxID := strings.TrimSpace(vars["mailbox_id"])
		if mailboxID == "" {
			writeHandlerError(w, r, apperror.InvalidArgumentField("mailbox_id is required", "mailbox_id"))
			return
		}
		ctx := r.Context()
		human, err := svcCtx.currentHuman(ctx)
		if err != nil {
			writeHandlerError(w, r, err)
			return
		}
		agent, err := svcCtx.requireOwnedAgent(ctx, human, vars["agent_id"])
		if err != nil {
			writeHandlerError(w, r, err)
			return
		}
		accountID, err := humanAccountID(ctx)
		if err != nil {
			writeHandlerError(w, r, err)
			return
		}
		orgID, err := svcCtx.canonicalOrganization(ctx, accountID, req.OrgID)
		if err != nil {
			writeHandlerError(w, r, err)
			return
		}
		data, err := svcCtx.Mailbox.AssignMailboxOrganization(ctx, agent.AgentID, mailboxID, orgID)
		if err != nil {
			writeHandlerError(w, r, err)
			return
		}
		response.WriteOK(w, data)
	}
}

// RemoveMailboxOrganizationHandler clears the owning organization of one verified
// paired Agent mailbox. Removal is owner-only; it remains available after the
// owner leaves the organization so a mailbox can never stay shared by accident.
func RemoveMailboxOrganizationHandler(svcCtx *ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		vars := pathvar.Vars(r)
		mailboxID := strings.TrimSpace(vars["mailbox_id"])
		if mailboxID == "" {
			writeHandlerError(w, r, apperror.InvalidArgumentField("mailbox_id is required", "mailbox_id"))
			return
		}
		ctx := r.Context()
		human, err := svcCtx.currentHuman(ctx)
		if err != nil {
			writeHandlerError(w, r, err)
			return
		}
		agent, err := svcCtx.requireOwnedAgent(ctx, human, vars["agent_id"])
		if err != nil {
			writeHandlerError(w, r, err)
			return
		}
		data, err := svcCtx.Mailbox.RemoveMailboxOrganization(ctx, agent.AgentID, mailboxID)
		if err != nil {
			writeHandlerError(w, r, err)
			return
		}
		response.WriteOK(w, data)
	}
}
