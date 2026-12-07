// Code scaffolded by goctl. Safe to edit.

package config

import (
	"github.com/zeromicro/go-zero/zrpc"
)

// Config 是「朋友动态」BFF 的下游 RPC 客户端配置：
//   - MomentsRPC：social-rpc 的 moments.v1（动态/点赞/评论 + 可见性判定）；
//   - UserRPC：identity-rpc 的 user.v1（作者/评论者昵称与头像）；
//   - ResourceRPC：resource-rpc 的 media.v1（动态图片 presigned URL、发布前的图片归属校验）。
//
// 跨域聚合只发生在 BFF 层（与 friends/media 域同一约定）。
type Config struct {
	MomentsRPC  zrpc.RpcClientConf
	UserRPC     zrpc.RpcClientConf
	ResourceRPC zrpc.RpcClientConf
}
