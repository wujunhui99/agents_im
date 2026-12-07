// Code scaffolded by goctl. Safe to edit.

package svc

import (
	"errors"

	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/moments/config"
	"github.com/wujunhui99/agents_im/service/identity/rpc/userclient"
	"github.com/wujunhui99/agents_im/service/resource/rpc/mediaclient"
	"github.com/wujunhui99/agents_im/service/social/rpc/momentsclient"
	"github.com/zeromicro/go-zero/rest"
	"github.com/zeromicro/go-zero/zrpc"

	"google.golang.org/grpc"
)

var (
	ErrMomentsRPCConfigRequired  = errors.New("moments rpc client config is required")
	ErrUserRPCConfigRequired     = errors.New("user rpc client config is required")
	ErrResourceRPCConfigRequired = errors.New("resource rpc client config is required")
)

type ServiceContext struct {
	Config      config.Config
	MomentsConn *grpc.ClientConn
	MomentsRPC  momentsclient.Moments
	UserRPC     userclient.User
	ResourceRPC mediaclient.Media
	DeviceAuth  rest.Middleware
}

func NewServiceContext(c config.Config, deviceAuth rest.Middleware) (*ServiceContext, error) {
	if !hasRPCClientConfig(c.MomentsRPC) {
		return nil, ErrMomentsRPCConfigRequired
	}
	if !hasRPCClientConfig(c.UserRPC) {
		return nil, ErrUserRPCConfigRequired
	}
	if !hasRPCClientConfig(c.ResourceRPC) {
		return nil, ErrResourceRPCConfigRequired
	}
	momentsCli, err := zrpc.NewClient(c.MomentsRPC)
	if err != nil {
		return nil, err
	}
	userCli, err := zrpc.NewClient(c.UserRPC)
	if err != nil {
		return nil, err
	}
	resourceCli, err := zrpc.NewClient(c.ResourceRPC)
	if err != nil {
		return nil, err
	}
	return &ServiceContext{
		Config:      c,
		MomentsConn: momentsCli.Conn(),
		MomentsRPC:  momentsclient.NewMoments(momentsCli),
		UserRPC:     userclient.NewUser(userCli),
		ResourceRPC: mediaclient.NewMedia(resourceCli),
		DeviceAuth:  deviceAuth,
	}, nil
}

func hasRPCClientConfig(conf zrpc.RpcClientConf) bool {
	return conf.Target != "" || len(conf.Endpoints) > 0 || (len(conf.Etcd.Hosts) > 0 && conf.Etcd.Key != "")
}
