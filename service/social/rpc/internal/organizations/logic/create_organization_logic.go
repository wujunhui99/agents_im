package logic

import (
	"context"
	"strconv"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/idgen"
	"github.com/wujunhui99/agents_im/pkg/publicid"
	"github.com/wujunhui99/agents_im/pkg/rpcerror"
	"github.com/wujunhui99/agents_im/service/social/rpc/internal/organizations/model"
	"github.com/wujunhui99/agents_im/service/social/rpc/internal/organizations/svc"
	orgpb "github.com/wujunhui99/agents_im_protocol/org/v1"
	"github.com/zeromicro/go-zero/core/logx"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

// createRetries 只覆盖 public_id / invite_code 随机碰撞；二者都是高熵随机值，
// 实际不会触发，重试只是把理论上的唯一键冲突变成成功而不是 500。
const createRetries = 5

type CreateOrganizationLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
	logx.Logger
}

func NewCreateOrganizationLogic(ctx context.Context, svcCtx *svc.ServiceContext) *CreateOrganizationLogic {
	return &CreateOrganizationLogic{ctx: ctx, svcCtx: svcCtx, Logger: logx.WithContext(ctx)}
}

func (l *CreateOrganizationLogic) CreateOrganization(in *orgpb.CreateOrganizationRequest) (*orgpb.OrganizationResponse, error) {
	creatorID, err := resolveAccountID(l.ctx, l.svcCtx, in.GetCreatorAccountId(), "creator_account_id")
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	name, err := validateOrganizationName(in.GetName())
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	description, err := validateOrganizationDescription(in.GetDescription())
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	maxMembers, err := validateCreateMaxMembers(in.GetMaxMembers(), l.svcCtx.Config.DefaultMaxMembers, l.svcCtx.Config.MaxMembersHardCap)
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	avatarMediaID, _, err := parseMediaID(in.GetAvatarMediaId(), "avatar_media_id")
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}

	orgIDStr, err := idgen.NewString()
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	orgID, err := strconv.ParseInt(orgIDStr, 10, 64)
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}

	var created *model.Organization
	for attempt := 0; attempt < createRetries; attempt++ {
		publicID, err := publicid.New(publicid.KindOrg)
		if err != nil {
			return nil, rpcerror.ToStatus(err)
		}
		inviteCode, err := newInviteCode()
		if err != nil {
			return nil, rpcerror.ToStatus(err)
		}

		attemptErr := l.svcCtx.OrganizationsModel.Transact(l.ctx, func(ctx context.Context, session sqlx.Session) error {
			orgs := l.svcCtx.OrganizationsModel.WithSession(session)
			members := l.svcCtx.OrganizationMembersModel.WithSession(session)

			row, err := orgs.InsertOrganization(ctx, &model.Organization{
				OrgId:         orgID,
				PublicId:      publicID,
				Name:          name,
				Description:   description,
				AvatarMediaId: avatarMediaID,
				MaxMembers:    maxMembers,
				InviteCode:    inviteCode,
				Status:        model.OrgStatusActive,
				CreatedBy:     creatorID,
			})
			if err != nil {
				return err
			}
			if _, err := members.UpsertActive(ctx, row.OrgId, creatorID, model.OrgRoleOwner); err != nil {
				return err
			}
			created = row
			return nil
		})
		if attemptErr == nil {
			return &orgpb.OrganizationResponse{Organization: toOrganization(created, "owner", 1)}, nil
		}
		if !model.IsUniqueViolation(attemptErr) {
			return nil, rpcerror.ToStatus(attemptErr)
		}
	}
	return nil, rpcerror.ToStatus(apperror.Internal("failed to allocate a unique organization id/invite code"))
}
