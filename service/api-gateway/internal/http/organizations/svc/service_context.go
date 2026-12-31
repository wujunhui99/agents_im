// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.1

package svc

import (
	"errors"

	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/organizations/config"
	"github.com/wujunhui99/agents_im/service/identity/rpc/agentownersv1"
	"github.com/wujunhui99/agents_im/service/identity/rpc/userclient"
	"github.com/wujunhui99/agents_im/service/social/rpc/agentsocialv1"
	"github.com/wujunhui99/agents_im/service/social/rpc/organizationsclient"
	"github.com/zeromicro/go-zero/rest"
	"github.com/zeromicro/go-zero/zrpc"

	"google.golang.org/grpc"
)

var (
	ErrOrganizationsRPCConfigRequired = errors.New("organizations rpc client config is required")
	ErrUserRPCConfigRequired          = errors.New("user rpc client config is required")
)

type ServiceContext struct {
	Config            config.Config
	OrganizationsConn *grpc.ClientConn
	OrganizationsRPC  organizationsclient.Organizations
	UserRPC           userclient.User
	AgentOwners       agentownersv1.AgentOwnersClient
	AgentSocial       agentsocialv1.AgentSocialClient
	DeviceAuth        rest.Middleware
}

func NewServiceContext(c config.Config, deviceAuth rest.Middleware) (*ServiceContext, error) {
	if !hasRPCClientConfig(c.OrganizationsRPC) {
		return nil, ErrOrganizationsRPCConfigRequired
	}
	if !hasRPCClientConfig(c.UserRPC) {
		return nil, ErrUserRPCConfigRequired
	}
	orgCli, err := zrpc.NewClient(c.OrganizationsRPC)
	if err != nil {
		return nil, err
	}
	userCli, err := zrpc.NewClient(c.UserRPC)
	if err != nil {
		return nil, err
	}
	return &ServiceContext{
		Config:            c,
		OrganizationsConn: orgCli.Conn(),
		OrganizationsRPC:  organizationsclient.NewOrganizations(orgCli),
		UserRPC:           userclient.NewUser(userCli),
		AgentOwners:       agentownersv1.NewAgentOwnersClient(userCli.Conn()),
		AgentSocial:       agentsocialv1.NewAgentSocialClient(orgCli.Conn()),
		DeviceAuth:        deviceAuth,
	}, nil
}

func hasRPCClientConfig(conf zrpc.RpcClientConf) bool {
	return conf.Target != "" || len(conf.Endpoints) > 0 || (len(conf.Etcd.Hosts) > 0 && conf.Etcd.Key != "")
}
