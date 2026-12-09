// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.1

package svc

import (
	"errors"

	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/auth/config"
	"github.com/wujunhui99/agents_im/service/identity/rpc/authclient"
	"github.com/zeromicro/go-zero/zrpc"

	"google.golang.org/grpc"
)

var ErrAuthRPCConfigRequired = errors.New("auth rpc client config is required")

type ServiceContext struct {
	Config       config.Config
	AuthConn     *grpc.ClientConn
	AuthRPC      authclient.Auth
	LoginAuthRPC authclient.LoginAuth
	AgentAuthRPC authclient.AgentAuth
	PasskeyAuth  authclient.PasskeyAuth
}

func NewServiceContext(c config.Config) (*ServiceContext, error) {
	if !hasRPCClientConfig(c.AuthRPC) {
		return nil, ErrAuthRPCConfigRequired
	}
	cli, err := zrpc.NewClient(c.AuthRPC)
	if err != nil {
		return nil, err
	}
	return &ServiceContext{
		AuthConn:     cli.Conn(),
		Config:       c,
		AuthRPC:      authclient.NewAuth(cli),
		LoginAuthRPC: authclient.NewLoginAuth(cli),
		AgentAuthRPC: authclient.NewAgentAuth(cli),
		PasskeyAuth:  authclient.NewPasskeyAuth(cli),
	}, nil
}

func hasRPCClientConfig(conf zrpc.RpcClientConf) bool {
	return conf.Target != "" || len(conf.Endpoints) > 0 || (len(conf.Etcd.Hosts) > 0 && conf.Etcd.Key != "")
}
