package svc

import (
	"context"
	"log"

	"github.com/wujunhui99/agents_im/pkg/publicid/pg"
	"github.com/wujunhui99/agents_im/service/auth/internal/rpc/user/config"
	"github.com/wujunhui99/agents_im/service/auth/internal/rpc/user/model"
	"github.com/wujunhui99/agents_im/service/resource/mediaclient"

	"github.com/zeromicro/go-zero/core/stores/postgres"
	"github.com/zeromicro/go-zero/zrpc"
)

// AvatarValidator 校验头像 media 的存在/归属/类型（media 域）。#533 起经 media-rpc，
// 不再直读 media_objects（脱 internal/mediavalidate）。
type AvatarValidator interface {
	ValidateAvatarMedia(ctx context.Context, ownerUserID string, mediaID string) error
}

type ServiceContext struct {
	Config        config.Config
	Accounts      model.AccountsModel
	Profiles      model.ProfilesModel
	AgentProfiles model.AgentProfilesModel
	AgentOwners   model.AgentOwnersModel
	// SignupAttribution writes first-touch UTM/origin attribution in the same
	// transaction as a newly created human account.
	SignupAttribution model.SignupAttributionModel
	// AgentOwnerFreeQuota is the effective owned-Agent quota for this process.
	AgentOwnerFreeQuota int

	AvatarValidator AvatarValidator

	// Directory 是 issue #704 的过渡读模型：把入站 hum_/med_ 解析成内部 id，
	// 并把资料投影里的 media 公开 id 补上。只读、同库、不成环。
	Directory *publicidpg.Directory
}

func NewServiceContext(c config.Config) *ServiceContext {
	conn := postgres.New(c.DataSource)
	accountsModel := model.NewAccountsModel(conn)
	profilesModel := model.NewProfilesModel(conn)
	agentProfilesModel := model.NewAgentProfilesModel(conn)
	agentOwnersModel := model.NewAgentOwnersModel(conn)
	quota := c.AgentOwnerFreeQuota
	if quota <= 0 {
		quota = 3
	}

	// 头像 media 校验经 media-rpc（#533，脱 internal/mediavalidate 直读 media_objects）。
	mediaCli, err := zrpc.NewClient(c.ResourceRPC)
	if err != nil {
		log.Fatalf("build media rpc client: %v", err)
	}

	return &ServiceContext{
		Config:              c,
		Accounts:            accountsModel,
		Profiles:            profilesModel,
		AgentProfiles:       agentProfilesModel,
		AgentOwners:         agentOwnersModel,
		SignupAttribution:   model.NewSignupAttributionModel(),
		AgentOwnerFreeQuota: quota,
		AvatarValidator:     newResourceRPCAvatarValidator(mediaclient.NewMedia(mediaCli)),
		Directory:           publicidpg.New(conn),
	}
}

// hasRPCClientConfig 判断 zrpc 客户端是否已配置（target / endpoints / etcd 任一）。
func hasRPCClientConfig(conf zrpc.RpcClientConf) bool {
	return conf.Target != "" || len(conf.Endpoints) > 0 || (len(conf.Etcd.Hosts) > 0 && conf.Etcd.Key != "")
}
