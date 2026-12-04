package logic

import (
	"context"
	"errors"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/rpcerror"
	"github.com/wujunhui99/agents_im/service/social/rpc/internal/organizations/model"
	"github.com/wujunhui99/agents_im/service/social/rpc/internal/organizations/svc"
	orgpb "github.com/wujunhui99/agents_im_protocol/org/v1"
	"github.com/zeromicro/go-zero/core/logx"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

type RemoveMemberLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
	logx.Logger
}

func NewRemoveMemberLogic(ctx context.Context, svcCtx *svc.ServiceContext) *RemoveMemberLogic {
	return &RemoveMemberLogic{ctx: ctx, svcCtx: svcCtx, Logger: logx.WithContext(ctx)}
}

// RemoveMember 同时承载「移除成员」与「成员自己退出」（target == operator）：
//   - 自己退出复用 leaveLocked 的 owner 规则；
//   - owner 可移除 admin/member；admin 只能移除 member；owner 自身不可被移除。
func (l *RemoveMemberLogic) RemoveMember(in *orgpb.RemoveOrganizationMemberRequest) (*orgpb.OrganizationMemberResponse, error) {
	org, err := resolveOrganization(l.ctx, l.svcCtx, in.GetOrgId())
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	operatorID, err := resolveAccountID(l.ctx, l.svcCtx, in.GetOperatorAccountId(), "operator_account_id")
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	targetID, err := resolveAccountID(l.ctx, l.svcCtx, in.GetAccountId(), "account_id")
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}

	var removed *model.OrganizationMember
	err = l.svcCtx.OrganizationsModel.Transact(l.ctx, func(ctx context.Context, session sqlx.Session) error {
		orgs := l.svcCtx.OrganizationsModel.WithSession(session)
		members := l.svcCtx.OrganizationMembersModel.WithSession(session)

		locked, err := orgs.LockActiveByID(ctx, org.OrgId)
		if err != nil {
			return organizationNotFound(err)
		}
		operator, err := requireActiveMember(ctx, members, locked.OrgId, operatorID)
		if err != nil {
			return err
		}
		if targetID == operatorID {
			removed, err = leaveLocked(ctx, orgs, members, locked.OrgId, operatorID)
			return err
		}
		if !isManagerRole(operator.Role) {
			return apperror.Forbidden("only organization owner or admin can remove members")
		}
		target, err := members.FindOne(ctx, locked.OrgId, targetID)
		if err != nil {
			if errors.Is(err, model.ErrNotFound) {
				return apperror.NotFound("organization member not found")
			}
			return err
		}
		if target.Status != model.OrgMemberStatusActive {
			return apperror.NotFound("organization member not found")
		}
		if target.Role == model.OrgRoleOwner {
			return apperror.Forbidden("organization owner cannot be removed; transfer or dissolve in P2")
		}
		if operator.Role == model.OrgRoleAdmin && target.Role != model.OrgRoleMember {
			return apperror.Forbidden("admins can only remove regular members")
		}
		removed, err = members.SetStatus(ctx, locked.OrgId, targetID, model.OrgMemberStatusLeft)
		return err
	})
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	resp, err := memberResponse(l.ctx, l.svcCtx, org, removed, false)
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	return resp, nil
}
