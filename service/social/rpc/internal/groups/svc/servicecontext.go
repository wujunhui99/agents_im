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

type ServiceContext struct {
	Config            config.Config
	GroupsModel       model.GroupsModel
	GroupMembersModel model.GroupMembersModel
	Directory         Directory
}

func NewServiceContext(c config.Config) *ServiceContext {
	conn := postgres.New(c.DataSource)
	return &ServiceContext{
		Config:            c,
		GroupsModel:       model.NewGroupsModel(conn),
		GroupMembersModel: model.NewGroupMembersModel(conn),
		Directory:         publicidpg.New(conn),
	}
}
