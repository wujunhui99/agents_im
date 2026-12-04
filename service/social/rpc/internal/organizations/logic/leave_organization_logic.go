package logic

import (
	"context"

	"github.com/wujunhui99/agents_im/pkg/rpcerror"
	"github.com/wujunhui99/agents_im/service/social/rpc/internal/organizations/model"
	"github.com/wujunhui99/agents_im/service/social/rpc/internal/organizations/svc"
	orgpb "github.com/wujunhui99/agents_im_protocol/org/v1"
	"github.com/zeromicro/go-zero/core/logx"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

type LeaveOrganizationLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
	logx.Logger
}

func NewLeaveOrganizationLogic(ctx context.Context, svcCtx *svc.ServiceContext) *LeaveOrganizationLogic {
	return &LeaveOrganizationLogic{ctx: ctx, svcCtx: svcCtx, Logger: logx.WithContext(ctx)}
}

func (l *LeaveOrganizationLogic) LeaveOrganization(in *orgpb.LeaveOrganizationRequest) (*orgpb.OrganizationMemberResponse, error) {
	org, err := resolveOrganization(l.ctx, l.svcCtx, in.GetOrgId())
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	accountID, err := resolveAccountID(l.ctx, l.svcCtx, in.GetAccountId(), "account_id")
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	var left *model.OrganizationMember
	err = l.svcCtx.OrganizationsModel.Transact(l.ctx, func(ctx context.Context, session sqlx.Session) error {
		orgs := l.svcCtx.OrganizationsModel.WithSession(session)
		members := l.svcCtx.OrganizationMembersModel.WithSession(session)
		locked, err := orgs.LockActiveByID(ctx, org.OrgId)
		if err != nil {
			return organizationNotFound(err)
		}
		left, err = leaveLocked(ctx, orgs, members, locked.OrgId, accountID)
		return err
	})
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	resp, err := memberResponse(l.ctx, l.svcCtx, org, left, false)
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	return resp, nil
}
