package logic

import (
	"context"
	"fmt"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/rpcerror"
	"github.com/wujunhui99/agents_im/service/social/rpc/internal/organizations/model"
	"github.com/wujunhui99/agents_im/service/social/rpc/internal/organizations/svc"
	orgpb "github.com/wujunhui99/agents_im_protocol/org/v1"
	"github.com/zeromicro/go-zero/core/logx"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

type UpdateOrganizationLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
	logx.Logger
}

func NewUpdateOrganizationLogic(ctx context.Context, svcCtx *svc.ServiceContext) *UpdateOrganizationLogic {
	return &UpdateOrganizationLogic{ctx: ctx, svcCtx: svcCtx, Logger: logx.WithContext(ctx)}
}

func (l *UpdateOrganizationLogic) UpdateOrganization(in *orgpb.UpdateOrganizationRequest) (*orgpb.OrganizationResponse, error) {
	org, err := resolveOrganization(l.ctx, l.svcCtx, in.GetOrgId())
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	operatorID, err := resolveAccountID(l.ctx, l.svcCtx, in.GetOperatorAccountId(), "operator_account_id")
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}

	name := org.Name
	if in.GetName() != "" {
		if name, err = validateOrganizationName(in.GetName()); err != nil {
			return nil, rpcerror.ToStatus(err)
		}
	}
	description := org.Description
	if in.GetDescription() != "" {
		if description, err = validateOrganizationDescription(in.GetDescription()); err != nil {
			return nil, rpcerror.ToStatus(err)
		}
	}
	avatarMediaID := org.AvatarMediaId
	if in.GetAvatarMediaId() != "" {
		parsed, provided, err := parseMediaID(in.GetAvatarMediaId(), "avatar_media_id")
		if err != nil {
			return nil, rpcerror.ToStatus(err)
		}
		if provided {
			avatarMediaID = parsed
		}
	}
	newMaxMembers, setMaxMembers, err := validateUpdateMaxMembers(in.GetMaxMembers(), l.svcCtx.Config.MaxMembersHardCap)
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}

	var (
		updated *model.Organization
		role    int64
		count   int64
	)
	err = l.svcCtx.OrganizationsModel.Transact(l.ctx, func(ctx context.Context, session sqlx.Session) error {
		orgs := l.svcCtx.OrganizationsModel.WithSession(session)
		members := l.svcCtx.OrganizationMembersModel.WithSession(session)

		locked, err := orgs.LockActiveByID(ctx, org.OrgId)
		if err != nil {
			return organizationNotFound(err)
		}
		operator, err := ensureManager(ctx, members, org.OrgId, operatorID)
		if err != nil {
			return err
		}
		role = operator.Role
		if count, err = members.CountActive(ctx, org.OrgId); err != nil {
			return err
		}
		if setMaxMembers && newMaxMembers < count {
			return apperror.InvalidArgument(fmt.Sprintf("max_members cannot be lower than the current member count (%d)", count))
		}

		row, err := orgs.UpdateProfile(ctx, locked.OrgId, name, description, avatarMediaID)
		if err != nil {
			return err
		}
		if setMaxMembers {
			row, err = orgs.UpdateMaxMembers(ctx, locked.OrgId, newMaxMembers)
			if err != nil {
				return err
			}
		}
		updated = row
		return nil
	})
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	return &orgpb.OrganizationResponse{Organization: toOrganization(updated, organizationRoleToString(role), count)}, nil
}
