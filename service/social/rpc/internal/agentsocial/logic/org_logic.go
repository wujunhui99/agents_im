package logic

import (
	"context"
	"strconv"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/service/social/rpc/agentsocialv1"
	"github.com/wujunhui99/agents_im/service/social/rpc/internal/agentsocial/model"
	"github.com/wujunhui99/agents_im/service/social/rpc/internal/agentsocial/svc"
	orgmodel "github.com/wujunhui99/agents_im/service/social/rpc/internal/organizations/model"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

const auditActionOrgPolicyUpdated = "org_agent_policy_updated"

func policyPB(org *orgmodel.Organization, role string) *agentsocialv1.OrganizationAgentPolicy {
	if org == nil {
		return nil
	}
	return &agentsocialv1.OrganizationAgentPolicy{
		OrgId:                   organizationPublicID(org),
		AgentDirectoryEnabled:   org.AgentDirectoryEnabled,
		AgentAutoConnectEnabled: org.AgentAutoConnectEnabled,
		CurrentUserRole:         role,
	}
}

// GetOrganizationAgentPolicy reads the org Agent policy for an active member.
func GetOrganizationAgentPolicy(ctx context.Context, svcCtx *svc.ServiceContext, in *agentsocialv1.GetOrganizationAgentPolicyRequest) (*agentsocialv1.OrganizationAgentPolicyResponse, error) {
	org, err := resolveOrganization(ctx, svcCtx, in.GetOrgId())
	if err != nil {
		return nil, err
	}
	if org.Status != orgmodel.OrgStatusActive {
		return nil, apperror.NotFound("organization not found")
	}
	requester, err := resolveAccount(ctx, svcCtx, in.GetRequesterAccountId(), "requester_account_id")
	if err != nil {
		return nil, err
	}
	member, err := requireActiveMember(ctx, svcCtx, org.OrgId, requester.AccountID)
	if err != nil {
		return nil, err
	}
	return &agentsocialv1.OrganizationAgentPolicyResponse{
		Policy: policyPB(org, organizationRoleToString(member.Role)),
	}, nil
}

// UpdateOrganizationAgentPolicy lets an owner/admin enable or disable the org
// Agent directory and org auto-connect. It writes an audit row atomically.
func UpdateOrganizationAgentPolicy(ctx context.Context, svcCtx *svc.ServiceContext, in *agentsocialv1.UpdateOrganizationAgentPolicyRequest) (*agentsocialv1.OrganizationAgentPolicyResponse, error) {
	org, err := resolveOrganization(ctx, svcCtx, in.GetOrgId())
	if err != nil {
		return nil, err
	}
	operator, err := resolveAccount(ctx, svcCtx, in.GetOperatorAccountId(), "operator_account_id")
	if err != nil {
		return nil, err
	}
	var (
		updated *orgmodel.Organization
		role    int64
	)
	err = svcCtx.OrganizationsModel.Transact(ctx, func(ctx context.Context, session sqlx.Session) error {
		orgs := svcCtx.OrganizationsModel.WithSession(session)
		members := svcCtx.OrganizationMembersModel.WithSession(session)
		locked, err := orgs.LockActiveByID(ctx, org.OrgId)
		if err != nil {
			return organizationNotFound(err)
		}
		member, err := requireActiveMemberWith(ctx, members, locked.OrgId, operator.AccountID)
		if err != nil {
			return err
		}
		if err := ensureManager(member); err != nil {
			return err
		}
		role = member.Role
		updated, err = orgs.UpdateAgentPolicy(ctx, locked.OrgId, in.GetAgentDirectoryEnabled(), in.GetAgentAutoConnectEnabled())
		if err != nil {
			return organizationNotFound(err)
		}
		orgID := locked.OrgId
		return svcCtx.AuditModel.WithSession(session).InsertAudit(ctx, model.AuditRecord{
			Action:           auditActionOrgPolicyUpdated,
			ActorAccountID:   operator.AccountID,
			SubjectAccountID: "",
			OrgID:            &orgID,
			Detail: map[string]any{
				"agent_directory_enabled":    in.GetAgentDirectoryEnabled(),
				"agent_auto_connect_enabled": in.GetAgentAutoConnectEnabled(),
			},
		})
	})
	if err != nil {
		if appErr := apperror.From(err); appErr != nil && appErr.Code != apperror.CodeInternal {
			return nil, err
		}
		return nil, err
	}
	return &agentsocialv1.OrganizationAgentPolicyResponse{Policy: policyPB(updated, organizationRoleToString(role))}, nil
}

// ListOrganizationAgents lists org-visible Agents of active members to an
// active member when the org directory is enabled.
func ListOrganizationAgents(ctx context.Context, svcCtx *svc.ServiceContext, in *agentsocialv1.ListOrganizationAgentsRequest) (*agentsocialv1.ListOrganizationAgentsResponse, error) {
	org, err := resolveOrganization(ctx, svcCtx, in.GetOrgId())
	if err != nil {
		return nil, err
	}
	if org.Status != orgmodel.OrgStatusActive {
		return nil, apperror.NotFound("organization not found")
	}
	requester, err := resolveAccount(ctx, svcCtx, in.GetRequesterAccountId(), "requester_account_id")
	if err != nil {
		return nil, err
	}
	if _, err := requireActiveMember(ctx, svcCtx, org.OrgId, requester.AccountID); err != nil {
		return nil, err
	}
	if !org.AgentDirectoryEnabled {
		return nil, apperror.Forbidden("organization agent directory is disabled")
	}
	limit, offset := validateAgentPage(in.GetLimit(), in.GetOffset())
	records, total, err := svcCtx.Directory.ListOrganizationAgents(ctx, strconv.FormatInt(org.OrgId, 10), limit, offset)
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(records)*2)
	for _, record := range records {
		ids = append(ids, record.AgentAccountID, record.OwnerAccountID)
	}
	publicIDs, err := accountPublicMap(ctx, svcCtx, ids)
	if err != nil {
		return nil, err
	}
	orgPublic := organizationPublicID(org)
	agents := make([]*agentsocialv1.OrganizationAgent, 0, len(records))
	for _, record := range records {
		agents = append(agents, &agentsocialv1.OrganizationAgent{
			AgentId:        publicOrInternal(publicIDs, record.AgentAccountID),
			OwnerAccountId: publicOrInternal(publicIDs, record.OwnerAccountID),
			OrgIds:         []string{orgPublic},
		})
	}
	return &agentsocialv1.ListOrganizationAgentsResponse{
		OrgId:  orgPublic,
		Agents: agents,
		Total:  int32(total),
		Limit:  int32(limit),
		Offset: int32(offset),
	}, nil
}

// ListDiscoverableAgents lists org-visible Agents in the acting Agent's orgs
// (its own active orgs plus its human owner's active orgs, directory enabled).
func ListDiscoverableAgents(ctx context.Context, svcCtx *svc.ServiceContext, in *agentsocialv1.ListDiscoverableAgentsRequest) (*agentsocialv1.ListDiscoverableAgentsResponse, error) {
	caller, err := resolveAccount(ctx, svcCtx, in.GetCallerAgentId(), "caller_agent_id")
	if err != nil {
		return nil, err
	}
	if caller.AccountType != 2 {
		return nil, apperror.InvalidArgument("caller_agent_id must reference an Agent")
	}
	records, err := svcCtx.Directory.DiscoverOrgAgents(ctx, caller.AccountID)
	if err != nil {
		return nil, err
	}
	accountIDs := make([]string, 0, len(records)*2)
	orgIDs := make([]string, 0)
	seenOrg := map[string]struct{}{}
	for _, record := range records {
		accountIDs = append(accountIDs, record.AgentAccountID, record.OwnerAccountID)
		for _, id := range record.OrgIDs {
			if _, ok := seenOrg[id]; !ok {
				seenOrg[id] = struct{}{}
				orgIDs = append(orgIDs, id)
			}
		}
	}
	publicIDs, err := accountPublicMap(ctx, svcCtx, accountIDs)
	if err != nil {
		return nil, err
	}
	orgPublic := map[string]string{}
	if len(orgIDs) > 0 {
		orgPublic, err = svcCtx.Directory.OrganizationPublicIDs(ctx, orgIDs)
		if err != nil {
			return nil, err
		}
	}
	agents := make([]*agentsocialv1.OrganizationAgent, 0, len(records))
	for _, record := range records {
		ids := make([]string, 0, len(record.OrgIDs))
		for _, id := range record.OrgIDs {
			ids = append(ids, publicOrInternal(orgPublic, id))
		}
		agents = append(agents, &agentsocialv1.OrganizationAgent{
			AgentId:        publicOrInternal(publicIDs, record.AgentAccountID),
			OwnerAccountId: publicOrInternal(publicIDs, record.OwnerAccountID),
			OrgIds:         ids,
		})
	}
	return &agentsocialv1.ListDiscoverableAgentsResponse{Agents: agents}, nil
}

// CanViewAgentCard enforces card visibility for a viewer (human or Agent).
func CanViewAgentCard(ctx context.Context, svcCtx *svc.ServiceContext, in *agentsocialv1.CanViewAgentCardRequest) (*agentsocialv1.CanViewAgentCardResponse, error) {
	if svcCtx == nil || svcCtx.Directory == nil {
		return nil, apperror.Internal("agent social directory is not configured")
	}
	allowed, reason, err := svcCtx.Directory.CanViewAgentCard(ctx, in.GetViewerAccountId(), in.GetTargetAgentId())
	if err != nil {
		return nil, err
	}
	return &agentsocialv1.CanViewAgentCardResponse{Allowed: allowed, Reason: reason}, nil
}
