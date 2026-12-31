package svc

import (
	"context"

	publicidpg "github.com/wujunhui99/agents_im/pkg/publicid/pg"
	"github.com/wujunhui99/agents_im/service/social/rpc/internal/agentsocial/config"
	"github.com/wujunhui99/agents_im/service/social/rpc/internal/agentsocial/model"
	friendmodel "github.com/wujunhui99/agents_im/service/social/rpc/internal/friends/model"
	orgmodel "github.com/wujunhui99/agents_im/service/social/rpc/internal/organizations/model"
	"github.com/zeromicro/go-zero/core/stores/postgres"
)

// Directory is the read-only same-database projection used for ownership,
// visibility, org membership and Agent Card access checks.
type Directory interface {
	AccountRecord(ctx context.Context, ref string) (*publicidpg.AccountRecord, error)
	AccountPublicIDs(ctx context.Context, internalIDs []string) (map[string]string, error)
	OrganizationPublicIDs(ctx context.Context, internalIDs []string) (map[string]string, error)
	OwnedAgentIDs(ctx context.Context, ownerRef string) ([]string, error)
	RequiresOwnerApproval(ctx context.Context, requesterRef, targetRef string) (bool, error)
	ListOrganizationAgents(ctx context.Context, orgInternalID string, limit, offset int64) ([]publicidpg.OrgAgentRecord, int64, error)
	DiscoverOrgAgents(ctx context.Context, viewerRef string) ([]publicidpg.OrgAgentRecord, error)
	CanViewAgentCard(ctx context.Context, viewerRef, targetRef string) (bool, string, error)
}

var _ Directory = (*publicidpg.Directory)(nil)

type ServiceContext struct {
	Config                   config.Config
	FriendshipModel          friendmodel.FriendshipsModel
	OrganizationsModel       orgmodel.OrganizationsModel
	OrganizationMembersModel orgmodel.OrganizationMembersModel
	AuditModel               model.AuditModel
	Directory                Directory
}

func NewServiceContext(c config.Config) *ServiceContext {
	conn := postgres.New(c.DataSource)
	return &ServiceContext{
		Config:                   c,
		FriendshipModel:          friendmodel.NewFriendshipsModel(conn),
		OrganizationsModel:       orgmodel.NewOrganizationsModel(conn),
		OrganizationMembersModel: orgmodel.NewOrganizationMembersModel(conn),
		AuditModel:               model.NewAuditModel(conn),
		Directory:                publicidpg.New(conn),
	}
}
