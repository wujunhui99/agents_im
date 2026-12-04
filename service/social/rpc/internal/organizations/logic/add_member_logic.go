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

type AddMemberLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
	logx.Logger
}

func NewAddMemberLogic(ctx context.Context, svcCtx *svc.ServiceContext) *AddMemberLogic {
	return &AddMemberLogic{ctx: ctx, svcCtx: svcCtx, Logger: logx.WithContext(ctx)}
}

func (l *AddMemberLogic) AddMember(in *orgpb.AddOrganizationMemberRequest) (*orgpb.OrganizationMemberResponse, error) {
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
	if targetID == operatorID {
		return nil, rpcerror.ToStatus(apperror.InvalidArgument("cannot add yourself; you are already a member"))
	}
	role, _, err := validateAddedRole(in.GetRole())
	if err != nil {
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
		if _, err := ensureManager(ctx, members, locked.OrgId, operatorID); err != nil {
			return err
		}
		existing, err := members.FindOne(ctx, locked.OrgId, targetID)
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
		member, err = members.UpsertActive(ctx, locked.OrgId, targetID, role)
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
