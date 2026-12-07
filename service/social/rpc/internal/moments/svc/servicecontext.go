package svc

import (
	"context"

	publicidpg "github.com/wujunhui99/agents_im/pkg/publicid/pg"
	"github.com/wujunhui99/agents_im/service/social/rpc/internal/friends/model"
	"github.com/wujunhui99/agents_im/service/social/rpc/internal/moments/config"
	momentmodel "github.com/wujunhui99/agents_im/service/social/rpc/internal/moments/model"
	"github.com/zeromicro/go-zero/core/stores/postgres"
)

// Directory 是 public_id <-> 内部 id 解析入口（与 friends 域同一实现）。
// 抽成接口是为了让 moments logic 单测注入 fake，不触碰真实数据库。
type Directory interface {
	Account(ctx context.Context, ref string) (publicidpg.Resolved, error)
	Accounts(ctx context.Context, refs []string) ([]publicidpg.Resolved, error)
	AccountPublicIDs(ctx context.Context, internalIDs []string) (map[string]string, error)
	Media(ctx context.Context, ref string) (publicidpg.Resolved, error)
	MediaPublicIDs(ctx context.Context, internalIDs []string) (map[string]string, error)
}

type ServiceContext struct {
	Config          config.Config
	MomentModel     momentmodel.MomentsModel
	FriendshipModel model.FriendshipsModel
	Directory       Directory
}

func NewServiceContext(c config.Config) *ServiceContext {
	conn := postgres.New(c.DataSource)
	return &ServiceContext{
		Config:          c,
		MomentModel:     momentmodel.NewMomentsModel(conn),
		FriendshipModel: model.NewFriendshipsModel(conn),
		Directory:       publicidpg.New(conn),
	}
}
