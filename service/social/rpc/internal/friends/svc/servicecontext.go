package svc

import (
	"context"

	publicidpg "github.com/wujunhui99/agents_im/pkg/publicid/pg"
	"github.com/wujunhui99/agents_im/service/social/rpc/internal/friends/config"
	"github.com/wujunhui99/agents_im/service/social/rpc/internal/friends/model"
	"github.com/zeromicro/go-zero/core/stores/postgres"
)

// Directory 是 issue #704 的 public_id <-> 内部 id 解析入口。生产实现是
// *publicidpg.Directory；抽成接口是为了让 logic 单测可以注入 fake，
// 不触碰真实数据库。
type Directory interface {
	Account(ctx context.Context, ref string) (publicidpg.Resolved, error)
	AccountPublicIDs(ctx context.Context, internalIDs []string) (map[string]string, error)
}

// OwnershipDirectory resolves the explicit human -> Agent ownership relation
// (agent_owners, migration 049). Same-owner Agents are derived as accepted
// friends so they never need a friend request and cannot be unfriended.
type OwnershipDirectory interface {
	AgentsShareOwner(ctx context.Context, refA, refB string) (bool, error)
	OwnedSiblingAgents(ctx context.Context, ref string) ([]string, error)
	// RequiresOwnerApproval reports whether a friend request between the two
	// agents is a cross-owner Agent request that only the target's human owner
	// may accept or reject (issue #738).
	RequiresOwnerApproval(ctx context.Context, requesterRef, targetRef string) (bool, error)
	// Org auto-connect derived relationships (issue #738); never materialized.
	AreOrgAutoConnectedAgents(ctx context.Context, refA, refB string) (bool, error)
	OrgAutoConnectedAgentIDs(ctx context.Context, ref string) ([]string, error)
}

type ServiceContext struct {
	Config          config.Config
	FriendshipModel model.FriendshipsModel
	Directory       Directory
	Ownership       OwnershipDirectory
}

func NewServiceContext(c config.Config) *ServiceContext {
	conn := postgres.New(c.DataSource)
	dir := publicidpg.New(conn)
	return &ServiceContext{
		Config:          c,
		FriendshipModel: model.NewFriendshipsModel(conn),
		Directory:       dir,
		Ownership:       dir,
	}
}
