// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.1

package svc

import (
	"errors"

	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/user/config"
	"github.com/wujunhui99/agents_im/service/identity/rpc/agentownersv1"
	"github.com/wujunhui99/agents_im/service/identity/rpc/userclient"
	"github.com/zeromicro/go-zero/rest"
	"github.com/zeromicro/go-zero/zrpc"

	"google.golang.org/grpc"
)

var ErrUserRPCConfigRequired = errors.New("user rpc client config is required")

type ServiceContext struct {
	Config           config.Config
	UserConn         *grpc.ClientConn
	UserRPC          userclient.User
	AccountDirectory userclient.AccountDirectory
	AgentOwners      agentownersv1.AgentOwnersClient
	DeviceAuth       rest.Middleware
}

func NewServiceContext(c config.Config, deviceAuth rest.Middleware) (*ServiceContext, error) {
	if !hasRPCClientConfig(c.UserRPC) {
		return nil, ErrUserRPCConfigRequired
	}
	cli, err := zrpc.NewClient(c.UserRPC)
	if err != nil {
		return nil, err
	}
	return &ServiceContext{
		UserConn:         cli.Conn(),
		Config:           c,
		UserRPC:          userclient.NewUser(cli),
		AccountDirectory: userclient.NewAccountDirectory(cli),
		AgentOwners:      agentownersv1.NewAgentOwnersClient(cli.Conn()),
		DeviceAuth:       deviceAuth,
	}, nil
}

func hasRPCClientConfig(conf zrpc.RpcClientConf) bool {
	return conf.Target != "" || len(conf.Endpoints) > 0 || (len(conf.Etcd.Hosts) > 0 && conf.Etcd.Key != "")
}
