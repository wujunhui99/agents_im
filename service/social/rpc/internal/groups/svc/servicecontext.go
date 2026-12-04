package svc

import (
	"context"

	publicidpg "github.com/wujunhui99/agents_im/pkg/publicid/pg"
	"github.com/wujunhui99/agents_im/service/social/rpc/internal/groups/config"
	"github.com/wujunhui99/agents_im/service/social/rpc/internal/groups/model"
	"github.com/zeromicro/go-zero/core/stores/postgres"
)

// Directory 是 issue #704 的 public_id <-> 内部 id 解析入口。生产实现是
// *publicidpg.Directory；抽成接口是为了让 logic 单测可以注入 fake，
// 不触碰真实数据库。
type Directory interface {
	Account(ctx context.Context, ref string) (publicidpg.Resolved, error)
	Accounts(ctx context.Context, refs []string) ([]publicidpg.Resolved, error)
	AccountPublicIDs(ctx context.Context, internalIDs []string) (map[string]string, error)
	Group(ctx context.Context, ref string) (publicidpg.Resolved, error)
	GroupPublicIDs(ctx context.Context, internalIDs []string) (map[string]string, error)
}

// OrganizationDirectory 是组织域只读投影：群归属组织（groups.org_id）需要
// 解析 org 公共 id、校验成员资格、并在群详情里带出 public_org_id。
// 抽成独立接口（而不是塞进 Directory）是为了让既有 groups 单测的 fake 保持精简。
// 编译期保证共享 directory 同时满足 groups 对组织只读投影的依赖。
var _ OrganizationDirectory = (*publicidpg.Directory)(nil)

type OrganizationDirectory interface {
	Organization(ctx context.Context, ref string) (publicidpg.Resolved, error)
	OrganizationMember(ctx context.Context, orgInternal, accountInternal string) (bool, error)
	OrganizationPublicIDs(ctx context.Context, internalIDs []string) (map[string]string, error)
}

type ServiceContext struct {
	Config            config.Config
	GroupsModel       model.GroupsModel
	GroupMembersModel model.GroupMembersModel
	Directory         Directory
	Organizations     OrganizationDirectory
}

func NewServiceContext(c config.Config) *ServiceContext {
	conn := postgres.New(c.DataSource)
	directory := publicidpg.New(conn)
	return &ServiceContext{
		Config:            c,
		GroupsModel:       model.NewGroupsModel(conn),
		GroupMembersModel: model.NewGroupMembersModel(conn),
		Directory:         directory,
		Organizations:     directory,
	}
}
