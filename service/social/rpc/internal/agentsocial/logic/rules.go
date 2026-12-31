package logic

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	publicidpg "github.com/wujunhui99/agents_im/pkg/publicid/pg"
	"github.com/wujunhui99/agents_im/service/social/rpc/internal/agentsocial/svc"
	orgmodel "github.com/wujunhui99/agents_im/service/social/rpc/internal/organizations/model"
)

const (
	defaultAgentPageLimit = 20
	maxAgentPageLimit     = 100
)

func formatTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

func organizationRoleToString(role int64) string {
	switch role {
	case orgmodel.OrgRoleOwner:
		return "owner"
	case orgmodel.OrgRoleAdmin:
		return "admin"
	default:
		return "member"
	}
}

func validateAgentPage(limit, offset int32) (int64, int64) {
	if limit <= 0 {
		limit = defaultAgentPageLimit
	}
	if limit > maxAgentPageLimit {
		limit = maxAgentPageLimit
	}
	if offset < 0 {
		offset = 0
	}
	return int64(limit), int64(offset)
}

func resolveAccount(ctx context.Context, svcCtx *svc.ServiceContext, ref, field string) (*publicidpg.AccountRecord, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return nil, apperror.InvalidArgument(field + " is required")
	}
	if svcCtx == nil || svcCtx.Directory == nil {
		return nil, apperror.Internal("agent social directory is not configured")
	}
	record, err := svcCtx.Directory.AccountRecord(ctx, ref)
	if err != nil {
		if errors.Is(err, publicidpg.ErrNotFound) {
			return nil, apperror.NotFound(field + " not found")
		}
		return nil, err
	}
	return record, nil
}

func resolveHumanOwner(ctx context.Context, svcCtx *svc.ServiceContext, ref string) (*publicidpg.AccountRecord, error) {
	record, err := resolveAccount(ctx, svcCtx, ref, "owner_account_id")
	if err != nil {
		return nil, err
	}
	if record.AccountType == 2 {
		return nil, apperror.Forbidden("only a human owner can perform this action")
	}
	return record, nil
}

func resolveOrganization(ctx context.Context, svcCtx *svc.ServiceContext, ref string) (*orgmodel.Organization, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return nil, apperror.InvalidArgument("org_id is required")
	}
	if len([]rune(ref)) > 64 {
		return nil, apperror.InvalidArgument("org_id must be 64 characters or fewer")
	}
	if strings.HasPrefix(ref, "org_") {
		org, err := svcCtx.OrganizationsModel.FindByPublicID(ctx, ref)
		if err != nil {
			return nil, organizationNotFound(err)
		}
		return org, nil
	}
	orgID, err := strconv.ParseInt(ref, 10, 64)
	if err != nil || orgID <= 0 {
		return nil, apperror.InvalidArgument("org_id is invalid")
	}
	org, err := svcCtx.OrganizationsModel.FindByID(ctx, orgID)
	if err != nil {
		return nil, organizationNotFound(err)
	}
	return org, nil
}

func organizationNotFound(err error) error {
	if errors.Is(err, orgmodel.ErrNotFound) {
		return apperror.NotFound("organization not found")
	}
	return err
}

func requireActiveMember(ctx context.Context, svcCtx *svc.ServiceContext, orgID int64, accountID string) (*orgmodel.OrganizationMember, error) {
	return requireActiveMemberWith(ctx, svcCtx.OrganizationMembersModel, orgID, accountID)
}

func requireActiveMemberWith(ctx context.Context, members orgmodel.OrganizationMembersModel, orgID int64, accountID string) (*orgmodel.OrganizationMember, error) {
	member, err := members.FindOne(ctx, orgID, accountID)
	if err != nil {
		if errors.Is(err, orgmodel.ErrNotFound) {
			return nil, apperror.Forbidden("requester is not an organization member")
		}
		return nil, err
	}
	if member.Status != orgmodel.OrgMemberStatusActive {
		return nil, apperror.Forbidden("requester is not an organization member")
	}
	return member, nil
}

func organizationPublicID(org *orgmodel.Organization) string {
	if org == nil {
		return ""
	}
	if org.PublicId != "" {
		return org.PublicId
	}
	return strconv.FormatInt(org.OrgId, 10)
}

func ensureManager(member *orgmodel.OrganizationMember) error {
	if member.Role != orgmodel.OrgRoleOwner && member.Role != orgmodel.OrgRoleAdmin {
		return apperror.Forbidden("only organization owner or admin can manage the organization")
	}
	return nil
}

func accountPublicMap(ctx context.Context, svcCtx *svc.ServiceContext, ids []string) (map[string]string, error) {
	out := make(map[string]string, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	resolved, err := svcCtx.Directory.AccountPublicIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	for k, v := range resolved {
		out[k] = v
	}
	return out, nil
}

func publicOrInternal(public map[string]string, internal string) string {
	if value := public[internal]; value != "" {
		return value
	}
	return internal
}
