// Package svc 汇总 social-rpc 两个业务域的 ServiceContext：friends 与 groups。
// 两者各自保持独立的依赖与数据层（friendships vs groups/group_members，表不变），
// 但共享同一个进程、端口与 Telemetry。
package svc

import (
	agentsocialconfig "github.com/wujunhui99/agents_im/service/social/rpc/internal/agentsocial/config"
	agentsocialsvc "github.com/wujunhui99/agents_im/service/social/rpc/internal/agentsocial/svc"
	"github.com/wujunhui99/agents_im/service/social/rpc/internal/config"
	friendsconfig "github.com/wujunhui99/agents_im/service/social/rpc/internal/friends/config"
	friendssvc "github.com/wujunhui99/agents_im/service/social/rpc/internal/friends/svc"
	groupsconfig "github.com/wujunhui99/agents_im/service/social/rpc/internal/groups/config"
	groupssvc "github.com/wujunhui99/agents_im/service/social/rpc/internal/groups/svc"
	organizationsconfig "github.com/wujunhui99/agents_im/service/social/rpc/internal/organizations/config"
	organizationssvc "github.com/wujunhui99/agents_im/service/social/rpc/internal/organizations/svc"
)

type ServiceContext struct {
	Config        config.Config
	Friends       *friendssvc.ServiceContext
	Groups        *groupssvc.ServiceContext
	Organizations *organizationssvc.ServiceContext
	AgentSocial   *agentsocialsvc.ServiceContext
}

func NewServiceContext(c config.Config) *ServiceContext {
	return &ServiceContext{
		Config: c,
		// 两个域共用同一个 Postgres DataSource；各自的 svc 只构造本域的 model。
		Friends: friendssvc.NewServiceContext(friendsconfig.Config{DataSource: c.DataSource}),
		Groups:  groupssvc.NewServiceContext(groupsconfig.Config{DataSource: c.DataSource}),
		// 组织子域共享同一个 Postgres，但保留独立 model/svc；成员上限配置从聚合配置注入。
		Organizations: organizationssvc.NewServiceContext(organizationsconfig.Config{
			DataSource:        c.DataSource,
			DefaultMaxMembers: c.Organization.DefaultMaxMembers,
			MaxMembersHardCap: c.Organization.MaxMembersHardCap,
		}),
		AgentSocial: agentsocialsvc.NewServiceContext(agentsocialconfig.Config{DataSource: c.DataSource}),
	}
}
