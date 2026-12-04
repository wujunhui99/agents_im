// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.1

package config

import (
	"github.com/zeromicro/go-zero/zrpc"
)

type Config struct {
	GroupsRPC zrpc.RpcClientConf
	// UserRPC：BFF 聚合用，补全群成员资料 + 建群/加成员前校验用户存在。
	UserRPC zrpc.RpcClientConf
}
