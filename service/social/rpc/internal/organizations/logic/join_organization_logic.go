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

type JoinOrganizationLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
	logx.Logger
}

func NewJoinOrganizationLogic(ctx context.Context, svcCtx *svc.ServiceContext) *JoinOrganizationLogic {
	return &JoinOrganizationLogic{ctx: ctx, svcCtx: svcCtx, Logger: logx.WithContext(ctx)}
}

func (l *JoinOrganizationLogic) JoinOrganization(in *orgpb.JoinOrganizationRequest) (*orgpb.OrganizationMemberResponse, error) {
	accountID, err := resolveAccountID(l.ctx, l.svcCtx, in.GetAccountId(), "account_id")
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	inviteCode, err := validateInviteCode(in.GetInviteCode())
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	org, err := l.svcCtx.OrganizationsModel.FindByInviteCode(l.ctx, inviteCode)
	if err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return nil, rpcerror.ToStatus(apperror.NotFound("invalid invite code"))
		}
		return nil, rpcerror.ToStatus(err)
	}

	var (
		member        *model.OrganizationMember
		alreadyMember bool
	)
	err = l.svcCtx.OrganizationsModel.Transact(l.ctx, func(ctx context.Context, session sqlx.Session) error {
		orgs := l.svcCtx.OrganizationsModel.WithSession(session)
		members := l.svcCtx.OrganizationMembersModel.WithSession(session)
		locked, err := orgs.LockActiveByID(ctx, org.OrgId)
		if err != nil {
			return organizationNotFound(err)
		}
		existing, err := members.FindOne(ctx, locked.OrgId, accountID)
		switch {
		case err == nil && existing.Status == model.OrgMemberStatusActive:
			member, alreadyMember = existing, true
			return nil
		case err == nil && existing.Status == model.OrgMemberStatusBanned:
			return apperror.Forbidden("account is banned from this organization")
		case err != nil && !errors.Is(err, model.ErrNotFound):
			return err
		}
		count, err := members.CountActive(ctx, locked.OrgId)
		if err != nil {
			return err
		}
		if count >= locked.MaxMembers {
			return memberLimitReached(locked.MaxMembers)
		}
		member, err = members.UpsertActive(ctx, locked.OrgId, accountID, model.OrgRoleMember)
		return err
	})
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	resp, err := memberResponse(l.ctx, l.svcCtx, org, member, alreadyMember)
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	return resp, nil
}
