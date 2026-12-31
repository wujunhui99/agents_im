// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.1

package config

import (
	"github.com/zeromicro/go-zero/zrpc"
)

type Config struct {
	OrganizationsRPC zrpc.RpcClientConf
	// UserRPC：BFF 聚合用，补全组织成员/创建者资料。
	UserRPC zrpc.RpcClientConf
}
