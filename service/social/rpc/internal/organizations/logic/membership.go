package logic

import (
	"context"
	"errors"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/service/social/rpc/internal/organizations/model"
	"github.com/wujunhui99/agents_im/service/social/rpc/internal/organizations/svc"
	orgpb "github.com/wujunhui99/agents_im_protocol/org/v1"
)

// memberResponse 构造单成员响应，补齐 public_org_id / public_account_id / account_kind。
func memberResponse(ctx context.Context, svcCtx *svc.ServiceContext, org *model.Organization, member *model.OrganizationMember, alreadyMember bool) (*orgpb.OrganizationMemberResponse, error) {
	publicAccounts, err := accountPublicIDs(ctx, svcCtx, []string{member.AccountId})
	if err != nil {
		return nil, err
	}
	kinds, err := accountKinds(ctx, svcCtx, []string{member.AccountId})
	if err != nil {
		return nil, err
	}
	return &orgpb.OrganizationMemberResponse{
		Member: toOrganizationMember(
			member,
			organizationPublicID(org),
			publicIDOrInternal(publicAccounts, member.AccountId),
			kinds[member.AccountId],
		),
		AlreadyMember: alreadyMember,
	}, nil
}

// leaveLocked 在已锁定组织行的事务内把成员置为 left。owner 只有在是唯一 active
// 成员时才允许退出，此时组织同时被标记为 dissolved（P1 的「解散」路径；有其它
// active 成员时须先转让，转让本身留 P2）。
func leaveLocked(ctx context.Context, orgs model.OrganizationsModel, members model.OrganizationMembersModel, orgID int64, accountID string) (*model.OrganizationMember, error) {
	member, err := members.FindOne(ctx, orgID, accountID)
	if err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return nil, apperror.NotFound("organization member not found")
		}
		return nil, err
	}
	if member.Status != model.OrgMemberStatusActive {
		return nil, apperror.NotFound("organization member not found")
	}
	if member.Role == model.OrgRoleOwner {
		count, err := members.CountActive(ctx, orgID)
		if err != nil {
			return nil, err
		}
		if count > 1 {
			return nil, apperror.Forbidden("organization owner must transfer ownership or dissolve before leaving")
		}
		if err := orgs.SetStatus(ctx, orgID, model.OrgStatusDissolved); err != nil {
			return nil, err
		}
	}
	return members.SetStatus(ctx, orgID, accountID, model.OrgMemberStatusLeft)
}
