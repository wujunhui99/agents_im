package svc

import (
	"context"

	publicidpg "github.com/wujunhui99/agents_im/pkg/publicid/pg"
	"github.com/wujunhui99/agents_im/service/social/rpc/internal/organizations/config"
	"github.com/wujunhui99/agents_im/service/social/rpc/internal/organizations/model"
	"github.com/zeromicro/go-zero/core/stores/postgres"
)

const (
	// DefaultMaxMembers 是需求约定的默认成员上限（owner 计入）。
	DefaultMaxMembers = 200
	// DefaultMaxMembersHardCap 是未配置时的绝对硬顶。
	DefaultMaxMembersHardCap = 1000
)

// Directory 是 issue #704 的 public_id <-> 内部 id 解析入口。抽成接口是为了
// 让 logic 单测注入 fake，不触碰真实数据库。生产实现是 *publicidpg.Directory。
type Directory interface {
	Account(ctx context.Context, ref string) (publicidpg.Resolved, error)
	Accounts(ctx context.Context, refs []string) ([]publicidpg.Resolved, error)
	AccountPublicIDs(ctx context.Context, internalIDs []string) (map[string]string, error)
	AccountKinds(ctx context.Context, internalIDs []string) (map[string]string, error)
}

// 编译期保证生产 directory 满足组织域账号解析接口。
var _ Directory = (*publicidpg.Directory)(nil)

type ServiceContext struct {
	Config                   config.Config
	OrganizationsModel       model.OrganizationsModel
	OrganizationMembersModel model.OrganizationMembersModel
	Directory                Directory
}

func NewServiceContext(c config.Config) *ServiceContext {
	if c.DefaultMaxMembers <= 0 {
		c.DefaultMaxMembers = DefaultMaxMembers
	}
	if c.MaxMembersHardCap <= 0 {
		c.MaxMembersHardCap = DefaultMaxMembersHardCap
	}
	if c.MaxMembersHardCap < c.DefaultMaxMembers {
		c.MaxMembersHardCap = c.DefaultMaxMembers
	}
	conn := postgres.New(c.DataSource)
	return &ServiceContext{
		Config:                   c,
		OrganizationsModel:       model.NewOrganizationsModel(conn),
		OrganizationMembersModel: model.NewOrganizationMembersModel(conn),
		Directory:                publicidpg.New(conn),
	}
}
