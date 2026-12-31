// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.1

package config

import (
	"github.com/zeromicro/go-zero/zrpc"
)

type Config struct {
	FriendsRPC zrpc.RpcClientConf
	// UserRPC：BFF 聚合用，补全好友资料（friends rpc 不再跨域读用户表）。
	UserRPC zrpc.RpcClientConf
}
