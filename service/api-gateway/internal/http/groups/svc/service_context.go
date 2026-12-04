// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.1

package svc

import (
	"errors"

	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/groups/config"
	"github.com/wujunhui99/agents_im/service/identity/rpc/userclient"
	"github.com/wujunhui99/agents_im/service/social/rpc/groupsclient"
	"github.com/zeromicro/go-zero/rest"
	"github.com/zeromicro/go-zero/zrpc"

	"google.golang.org/grpc"
)

var (
	ErrGroupsRPCConfigRequired = errors.New("groups rpc client config is required")
	ErrUserRPCConfigRequired   = errors.New("user rpc client config is required")
)

type ServiceContext struct {
	Config     config.Config
	GroupsConn *grpc.ClientConn
	GroupsRPC  groupsclient.Groups
	UserRPC    userclient.User
	DeviceAuth rest.Middleware
}

func NewServiceContext(c config.Config, deviceAuth rest.Middleware) (*ServiceContext, error) {
	if !hasRPCClientConfig(c.GroupsRPC) {
		return nil, ErrGroupsRPCConfigRequired
	}
	if !hasRPCClientConfig(c.UserRPC) {
		return nil, ErrUserRPCConfigRequired
	}
	// zrpc 客户端内置 otel tracing 拦截器（go-zero 自带 Telemetry），无需额外注入。
	groupsCli, err := zrpc.NewClient(c.GroupsRPC)
	if err != nil {
		return nil, err
	}
	userCli, err := zrpc.NewClient(c.UserRPC)
	if err != nil {
		return nil, err
	}
	return &ServiceContext{
		GroupsConn: groupsCli.Conn(),
		Config:     c,
		GroupsRPC:  groupsclient.NewGroups(groupsCli),
		UserRPC:    userclient.NewUser(userCli),
		DeviceAuth: deviceAuth,
	}, nil
}

func hasRPCClientConfig(conf zrpc.RpcClientConf) bool {
	return conf.Target != "" || len(conf.Endpoints) > 0 || (len(conf.Etcd.Hosts) > 0 && conf.Etcd.Key != "")
}
