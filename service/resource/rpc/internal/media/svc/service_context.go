package svc

import (
	"context"
	"log"

	appconfig "github.com/wujunhui99/agents_im/pkg/config"
	"github.com/wujunhui99/agents_im/pkg/idgen"
	"github.com/wujunhui99/agents_im/pkg/objectstorage"
	publicidpg "github.com/wujunhui99/agents_im/pkg/publicid/pg"
	"github.com/wujunhui99/agents_im/service/resource/rpc/internal/media/config"
	"github.com/wujunhui99/agents_im/service/resource/rpc/internal/media/model"
	"github.com/zeromicro/go-zero/core/stores/postgres"
)

// PublicIDDirectory 是 media-rpc 需要的只读 internal<->public id 投影（pkg/publicid/pg
// Directory 的窄接口）。抽成接口是为了让 logic 单测用 fake 注入映射，不必起真实 PG。
type PublicIDDirectory interface {
	// Media 把 med_... 或旧数字 media_id 解析成内部雪花 id。
	Media(ctx context.Context, ref string) (publicidpg.Resolved, error)
	// MediaPublicIDs 把内部 media_id 批量映射成 public_id（缺失的 key 不在 map 中）。
	MediaPublicIDs(ctx context.Context, internalIDs []string) (map[string]string, error)
	// Account 把 hum_... 或旧数字 account_id 解析成内部 id。
	Account(ctx context.Context, ref string) (publicidpg.Resolved, error)
	// AccountPublicIDs 把内部 account_id 批量映射成 public_id（缺失的 key 不在 map 中）。
	AccountPublicIDs(ctx context.Context, internalIDs []string) (map[string]string, error)
}

// media_id 雪花中段（12 位）布局：media 无单/群语义，route hint 宽度为 0（保留，恒传 0，
// 见 routedflake.go 与 ADR #529）；低 10 位机器号（默认 1024 实例），高 2 位为保留间隙。
// 扩副本调 Snowflake.MachineBits（机器号靠右收缩、不挪位）。
const (
	mediaHintBits           = 0
	defaultMediaMachineBits = 10
)

// ServiceContext 持有 media-rpc 的数据层与对象存储。media_objects 写入/读取走 goctl MediaModel
// （脱 internal/repository）。下载授权（EPIC #527 §4）的跨域编排在 media-api(BFF) 完成，故
// media-rpc 不持有任何跨域 rpc 客户端、保持叶子（无 rpc→rpc 调用）。
// Directory 只是同一 DB 连接上的只读投影（issue #704），同样不引入 rpc 依赖。
type ServiceContext struct {
	Config     config.Config
	MediaModel model.MediaObjectsModel
	MediaIDGen *idgen.RoutedFlake
	Store      objectstorage.ObjectStore
	Bucket     string
	// Directory 解析/映射 public_id；media-rpc 只读共享库，不写 public_id 之外的表。
	Directory PublicIDDirectory
}

func NewServiceContext(c config.Config) *ServiceContext {
	// media 模型与 public_id 目录共用同一个连接池（任务 #704：Directory 复用同一 DB conn）。
	conn := postgres.New(c.DataSource)
	mediaModel := model.NewMediaObjectsModel(conn)

	mediaIDGen, err := newMediaIDGenerator(c.Snowflake)
	if err != nil {
		log.Fatalf("build media id generator: %v", err)
	}

	osCfg, err := appconfig.ResolveObjectStorageConfig(c.ObjectStorage, "postgres")
	if err != nil {
		log.Fatalf("resolve object storage config: %v", err)
	}
	objectStore, err := objectstorage.NewStore(osCfg)
	if err != nil {
		log.Fatalf("build object storage: %v", err)
	}

	return &ServiceContext{
		Config:     c,
		MediaModel: mediaModel,
		MediaIDGen: mediaIDGen,
		Store:      objectStore,
		Bucket:     osCfg.Bucket,
		Directory:  publicidpg.New(conn),
	}
}

// newMediaIDGenerator 构造 media_id 的 RoutedFlake。机器号优先用 idgen.ResolveMachineID()
// （env AGENTS_IM_SNOWFLAKE_MACHINE_ID 或 StatefulSet pod ordinal）；解析不到时回退到
// 配置值（默认 0，适用单副本）。多副本部署须经 env/ordinal 注入唯一机器号，否则同毫秒碰撞。
func newMediaIDGenerator(cfg config.SnowflakeConfig) (*idgen.RoutedFlake, error) {
	machineBits := cfg.MachineBits
	if machineBits == 0 {
		machineBits = defaultMediaMachineBits
	}
	machineID := cfg.MachineID
	if resolved, err := idgen.ResolveMachineID(); err == nil {
		machineID = resolved
	}
	return idgen.NewRoutedFlake(idgen.RoutedFlakeConfig{
		HintBits:    mediaHintBits,
		MachineBits: machineBits,
		MachineID:   machineID,
	})
}
