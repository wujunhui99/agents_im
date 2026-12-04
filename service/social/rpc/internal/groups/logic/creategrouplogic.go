package logic

import (
	"context"
	"database/sql"

	"github.com/wujunhui99/agents_im/pkg/idgen"
	"github.com/wujunhui99/agents_im/pkg/publicid"
	"github.com/wujunhui99/agents_im/pkg/rpcerror"
	"github.com/wujunhui99/agents_im/service/social/rpc/internal/groups/model"
	"github.com/wujunhui99/agents_im/service/social/rpc/internal/groups/svc"
	groups "github.com/wujunhui99/agents_im_protocol/groups/v1"

	"github.com/zeromicro/go-zero/core/logx"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

type CreateGroupLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
	logx.Logger
}

func NewCreateGroupLogic(ctx context.Context, svcCtx *svc.ServiceContext) *CreateGroupLogic {
	return &CreateGroupLogic{ctx: ctx, svcCtx: svcCtx, Logger: logx.WithContext(ctx)}
}

func (l *CreateGroupLogic) CreateGroup(in *groups.CreateGroupRequest) (*groups.GroupResponse, error) {
	creatorUserID, err := resolveAccountID(l.ctx, l.svcCtx, in.GetCreatorUserId(), "creator_user_id")
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	name, err := validateGroupName(in.GetName())
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	description, err := validateGroupDescription(in.GetDescription())
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	memberUserIDs, err := resolveGroupMemberIDs(l.ctx, l.svcCtx, creatorUserID, in.GetMemberUserIds())
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	// 组织群（issue #704）：org_id 非空时必须存在，且创建者与初始成员都是该组织
	// 的 active 成员；个人群（org_id 空）的既有行为完全不变。
	orgID, err := resolveOrganizationID(l.ctx, l.svcCtx, in.GetOrgId())
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	orgColumn := sql.NullInt64{}
	if orgID > 0 {
		orgColumn = sql.NullInt64{Int64: orgID, Valid: true}
		for _, memberID := range memberUserIDs {
			if err := ensureOrganizationMember(l.ctx, l.svcCtx, orgID, memberID); err != nil {
				return nil, rpcerror.ToStatus(err)
			}
		}
	}

	groupID, err := idgen.NewString()
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	// groups.public_id 是新对外标识（issue #704）；内部 group_id 继续只做主键/FK。
	publicID, err := publicid.New(publicid.KindGrp)
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}

	// 事务边界在 Logic 层：建群与写入成员要么全成、要么全败。
	var created *model.Groups
	err = l.svcCtx.GroupsModel.Transact(l.ctx, func(ctx context.Context, session sqlx.Session) error {
		groupsModel := l.svcCtx.GroupsModel.WithSession(session)
		membersModel := l.svcCtx.GroupMembersModel.WithSession(session)

		g, err := groupsModel.InsertGroup(ctx, &model.Groups{
			GroupId:          groupID,
			PublicId:         publicID,
			Name:             name,
			Description:      description,
			CreatorAccountId: creatorUserID,
			OrgId:            orgColumn,
		})
		if err != nil {
			return err
		}
		created = g

		for _, userID := range memberUserIDs {
			role := model.MemberRoleMember
			if userID == creatorUserID {
				role = model.MemberRoleOwner
			}
			if _, err := membersModel.UpsertActiveMember(ctx, created.GroupId, userID, role); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	publicOrgs, err := organizationPublicIDs(l.ctx, l.svcCtx, []*model.Groups{created})
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	_, publicOrgID := groupOrgIDs(created, publicOrgs)
	return &groups.GroupResponse{Group: toGroup(created, "", publicOrgID)}, nil
}
