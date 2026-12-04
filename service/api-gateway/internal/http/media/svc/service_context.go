package svc

import (
	"errors"

	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/media/config"
	"github.com/wujunhui99/agents_im/service/msg/rpc/msgclient"
	"github.com/wujunhui99/agents_im/service/resource/rpc/mediaclient"
	"github.com/wujunhui99/agents_im/service/social/rpc/friendsclient"
	"github.com/wujunhui99/agents_im/service/social/rpc/groupsclient"
	"github.com/zeromicro/go-zero/rest"
	"github.com/zeromicro/go-zero/zrpc"

	"google.golang.org/grpc"
)

var (
	ErrResourceRPCConfigRequired = errors.New("media rpc client config is required")
	ErrMsgRPCConfigRequired      = errors.New("msg rpc client config is required")
	ErrFriendsRPCConfigRequired  = errors.New("friends rpc client config is required")
	ErrGroupsRPCConfigRequired   = errors.New("groups rpc client config is required")
)

// ServiceContext 持有 media-api(BFF) 的下游 rpc 客户端。下载授权（EPIC #527 §4，#532）在这一层
// 聚合：MsgRPC/FriendsRPC/GroupsRPC 做链路校验 + 私聊单向好友 / 群成员判定，再调 ResourceRPC 纯签发。
type ServiceContext struct {
	Config       config.Config
	ResourceConn *grpc.ClientConn
	ResourceRPC  mediaclient.Media
	MsgRPC       msgclient.Msg
	FriendsRPC   friendsclient.Friends
	GroupsRPC    groupsclient.Groups
	// DeviceAuth：gateway/internal/auth 的 JWT + 活跃会话中间件（共享一套鉴权）。
	DeviceAuth rest.Middleware
}

func NewServiceContext(c config.Config, deviceAuth rest.Middleware) (*ServiceContext, error) {
	if !hasRPCClientConfig(c.ResourceRPC) {
		return nil, ErrResourceRPCConfigRequired
	}
	mediaCli, err := zrpc.NewClient(c.ResourceRPC)
	if err != nil {
		return nil, err
	}
	if !hasRPCClientConfig(c.MsgRPC) {
		return nil, ErrMsgRPCConfigRequired
	}
	msgCli, err := zrpc.NewClient(c.MsgRPC)
	if err != nil {
		return nil, err
	}
	if !hasRPCClientConfig(c.FriendsRPC) {
		return nil, ErrFriendsRPCConfigRequired
	}
	friendsCli, err := zrpc.NewClient(c.FriendsRPC)
	if err != nil {
		return nil, err
	}
	if !hasRPCClientConfig(c.GroupsRPC) {
		return nil, ErrGroupsRPCConfigRequired
	}
	groupsCli, err := zrpc.NewClient(c.GroupsRPC)
	if err != nil {
		return nil, err
	}
	return &ServiceContext{
		ResourceConn: mediaCli.Conn(),
		Config:       c,
		ResourceRPC:  mediaclient.NewMedia(mediaCli),
		MsgRPC:       msgclient.NewMsg(msgCli),
		FriendsRPC:   friendsclient.NewFriends(friendsCli),
		GroupsRPC:    groupsclient.NewGroups(groupsCli),
		DeviceAuth:   deviceAuth,
	}, nil
}

func hasRPCClientConfig(conf zrpc.RpcClientConf) bool {
	return conf.Target != "" || len(conf.Endpoints) > 0 || (len(conf.Etcd.Hosts) > 0 && conf.Etcd.Key != "")
}
