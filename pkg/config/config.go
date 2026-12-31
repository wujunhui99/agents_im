package config

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"

	"github.com/wujunhui99/agents_im/pkg/observability"
	"github.com/zeromicro/go-zero/zrpc"
	"gopkg.in/yaml.v3"
)

type RPCConfig struct {
	Name          string
	ListenOn      string
	Auth          JWTAuthConfig
	StorageDriver string
	DataSource    string
	Redis         RedisConfig
	Presence      PresenceConfig
	Tracing       observability.TracingConfig
	MailRPC       zrpc.RpcClientConf
}

type JWTAuthConfig struct {
	AccessSecret string
	AccessExpire int64
}

type RedisConfig struct {
	Addr     string
	Password string
	DB       int
}

type PresenceConfig struct {
	Driver              string
	HeartbeatTTLSeconds int64
	KeyPrefix           string
}

type ObjectStorageConfig struct {
	Driver           string
	Endpoint         string
	ExternalEndpoint string
	Bucket           string
	Region           string
	UseSSL           bool
	ExternalUseSSL   *bool
	AccessKeyID      string
	SecretAccessKey  string
	// BucketLookup 选择 S3 寻址方式：""/"auto" 交给 SDK， "path" 强制
	// <endpoint>/<bucket>/<key>（自建 RustFS/MinIO 常用），"virtual" 强制
	// <bucket>.<endpoint>/<key>（腾讯云 COS 只接受 virtual-host 形式）。
	BucketLookup string `json:",optional"`
}

const (
	StorageDriverMemory       = "memory"
	StorageDriverPostgres     = "postgres"
	ObjectStorageDriverMemory = "memory"
	// ObjectStorageDriverRustFS 是 S3 兼容对象存储（RustFS，替代退役的 MinIO，见 #569）。旧值
	// "minio"/"s3" 作 legacy 别名仍被接受、归一化到本值（见 ResolveObjectStorageConfig），使存量
	// secret/配置在切换期不中断。
	ObjectStorageDriverRustFS = "rustfs"
	PresenceDriverMemory      = "memory"
	PresenceDriverRedis       = "redis"
)

const (
	defaultRedisAddr                   = "localhost:6379"
	defaultPresenceHeartbeatTTLSeconds = 60
	defaultPresenceRedisKeyPrefix      = "agents_im:presence"
	defaultObjectStorageBucket         = "agents-im-media"
	defaultObjectStorageRegion         = "us-east-1"
)

var ErrObjectStorageExternalEndpointLoopback = errors.New("object storage external endpoint cannot be loopback in production")

func DefaultJWTAuthConfig() JWTAuthConfig {
	return JWTAuthConfig{
		AccessSecret: "dev-jwt-secret-change-me",
		AccessExpire: 86400,
	}
}

func DefaultRedisConfig() RedisConfig {
	return RedisConfig{
		Addr: defaultRedisAddr,
		DB:   0,
	}
}

func DefaultPresenceConfig() PresenceConfig {
	return PresenceConfig{
		Driver:              PresenceDriverMemory,
		HeartbeatTTLSeconds: defaultPresenceHeartbeatTTLSeconds,
		KeyPrefix:           defaultPresenceRedisKeyPrefix,
	}
}

func ResolveStorageDriver(value string) string {
	value = strings.ToLower(strings.TrimSpace(os.ExpandEnv(value)))
	if value == "" {
		value = strings.ToLower(strings.TrimSpace(os.Getenv("AGENTS_IM_STORAGE_DRIVER")))
	}
	switch value {
	case "", StorageDriverMemory:
		return StorageDriverMemory
	case StorageDriverPostgres:
		return StorageDriverPostgres
	default:
		return value
	}
}

func ResolvePresenceDriver(value string) string {
	value = strings.ToLower(strings.TrimSpace(os.ExpandEnv(value)))
	if value == "" {
		value = strings.ToLower(strings.TrimSpace(os.Getenv("PRESENCE_DRIVER")))
	}
	switch value {
	case PresenceDriverRedis:
		return PresenceDriverRedis
	default:
		return PresenceDriverMemory
	}
}

func ResolveDataSource(value string) string {
	value = strings.TrimSpace(os.ExpandEnv(value))
	if value != "" {
		return value
	}
	for _, key := range []string{"DATABASE_URL", "AGENTS_IM_POSTGRES_DSN", "POSTGRES_DSN"} {
		if envValue := strings.TrimSpace(os.Getenv(key)); envValue != "" {
			return envValue
		}
	}
	return ""
}

func ResolveRedisConfig(cfg RedisConfig) (RedisConfig, error) {
	cfg.Addr = FirstNonEmpty(strings.TrimSpace(os.ExpandEnv(cfg.Addr)), os.Getenv("REDIS_ADDR"), os.Getenv("AGENTS_IM_REDIS_ADDR"), defaultRedisAddr)
	cfg.Password = FirstNonEmpty(strings.TrimSpace(os.ExpandEnv(cfg.Password)), os.Getenv("REDIS_PASSWORD"), os.Getenv("AGENTS_IM_REDIS_PASSWORD"))

	db, err := ResolveInt(cfg.DB, os.Getenv("REDIS_DB"), os.Getenv("AGENTS_IM_REDIS_DB"))
	if err != nil {
		return cfg, err
	}
	cfg.DB = db
	return cfg, nil
}

func ResolvePresenceConfig(cfg PresenceConfig) (PresenceConfig, error) {
	cfg.Driver = ResolvePresenceDriver(cfg.Driver)

	ttl, err := ResolveInt64(cfg.HeartbeatTTLSeconds, os.Getenv("PRESENCE_TTL_SECONDS"), os.Getenv("AGENTS_IM_PRESENCE_TTL_SECONDS"))
	if err != nil {
		return cfg, err
	}
	if ttl <= 0 {
		ttl = defaultPresenceHeartbeatTTLSeconds
	}
	cfg.HeartbeatTTLSeconds = ttl
	cfg.KeyPrefix = FirstNonEmpty(strings.TrimSpace(os.ExpandEnv(cfg.KeyPrefix)), os.Getenv("PRESENCE_KEY_PREFIX"), os.Getenv("AGENTS_IM_PRESENCE_KEY_PREFIX"), defaultPresenceRedisKeyPrefix)
	return cfg, nil
}

func ResolveObjectStorageConfig(cfg ObjectStorageConfig, storageDriver string) (ObjectStorageConfig, error) {
	driver := strings.ToLower(strings.TrimSpace(os.ExpandEnv(cfg.Driver)))
	if driver == "" {
		driver = strings.ToLower(strings.TrimSpace(FirstNonEmpty(os.Getenv("OBJECT_STORAGE_DRIVER"), os.Getenv("AGENTS_IM_OBJECT_STORAGE_DRIVER"))))
	}
	if driver == "" {
		if ResolveStorageDriver(storageDriver) == StorageDriverMemory {
			driver = ObjectStorageDriverMemory
		} else {
			driver = ObjectStorageDriverRustFS
		}
	}
	switch driver {
	case ObjectStorageDriverMemory:
		cfg.Driver = ObjectStorageDriverMemory
	case ObjectStorageDriverRustFS, "minio", "s3":
		// "minio"/"s3" 是 legacy 别名（MinIO 退役前的存量值），归一化到 rustfs（同走 S3 客户端）。
		cfg.Driver = ObjectStorageDriverRustFS
	default:
		return cfg, fmt.Errorf("unsupported object storage driver %q; use %q for dev/test memory mode or %q for S3-compatible storage (RustFS)", driver, ObjectStorageDriverMemory, ObjectStorageDriverRustFS)
	}

	cfg.Endpoint = FirstNonEmpty(strings.TrimSpace(os.ExpandEnv(cfg.Endpoint)), os.Getenv("OBJECT_STORAGE_ENDPOINT"), os.Getenv("AGENTS_IM_OBJECT_STORAGE_ENDPOINT"))
	cfg.ExternalEndpoint = FirstNonEmpty(strings.TrimSpace(os.ExpandEnv(cfg.ExternalEndpoint)), os.Getenv("OBJECT_STORAGE_EXTERNAL_ENDPOINT"), os.Getenv("AGENTS_IM_OBJECT_STORAGE_EXTERNAL_ENDPOINT"))
	cfg.Bucket = FirstNonEmpty(strings.TrimSpace(os.ExpandEnv(cfg.Bucket)), os.Getenv("OBJECT_STORAGE_BUCKET"), os.Getenv("AGENTS_IM_OBJECT_STORAGE_BUCKET"), defaultObjectStorageBucket)
	cfg.Region = FirstNonEmpty(strings.TrimSpace(os.ExpandEnv(cfg.Region)), os.Getenv("OBJECT_STORAGE_REGION"), os.Getenv("AGENTS_IM_OBJECT_STORAGE_REGION"), defaultObjectStorageRegion)
	cfg.AccessKeyID = FirstNonEmpty(strings.TrimSpace(os.ExpandEnv(cfg.AccessKeyID)), os.Getenv("OBJECT_STORAGE_ACCESS_KEY_ID"), os.Getenv("AGENTS_IM_OBJECT_STORAGE_ACCESS_KEY_ID"), os.Getenv("OSS_ROOT_USER"), os.Getenv("MINIO_ROOT_USER"))
	cfg.SecretAccessKey = FirstNonEmpty(strings.TrimSpace(os.ExpandEnv(cfg.SecretAccessKey)), os.Getenv("OBJECT_STORAGE_SECRET_ACCESS_KEY"), os.Getenv("AGENTS_IM_OBJECT_STORAGE_SECRET_ACCESS_KEY"), os.Getenv("OSS_ROOT_PASSWORD"), os.Getenv("MINIO_ROOT_PASSWORD"))
	cfg.BucketLookup = strings.ToLower(FirstNonEmpty(strings.TrimSpace(os.ExpandEnv(cfg.BucketLookup)), os.Getenv("OBJECT_STORAGE_BUCKET_LOOKUP"), os.Getenv("AGENTS_IM_OBJECT_STORAGE_BUCKET_LOOKUP")))
	switch cfg.BucketLookup {
	case "", "auto":
		cfg.BucketLookup = ""
	case "path", "virtual":
	case "dns":
		cfg.BucketLookup = "virtual"
	default:
		return cfg, fmt.Errorf("unsupported object storage bucket lookup %q; use \"path\" or \"virtual\"", cfg.BucketLookup)
	}

	useSSL, err := ResolveBool(cfg.UseSSL, os.Getenv("OBJECT_STORAGE_USE_SSL"), os.Getenv("AGENTS_IM_OBJECT_STORAGE_USE_SSL"))
	if err != nil {
		return cfg, err
	}
	cfg.UseSSL = useSSL

	externalUseSSLFallback := cfg.UseSSL
	if cfg.ExternalEndpoint != "" && cfg.ExternalEndpoint != cfg.Endpoint {
		externalUseSSLFallback = true
	}
	externalUseSSL, err := resolveOptionalBool(cfg.ExternalUseSSL, externalUseSSLFallback, os.Getenv("OBJECT_STORAGE_EXTERNAL_USE_SSL"), os.Getenv("AGENTS_IM_OBJECT_STORAGE_EXTERNAL_USE_SSL"))
	if err != nil {
		return cfg, err
	}
	cfg.ExternalUseSSL = externalUseSSL
	if err := ValidateObjectStorageConfig(cfg, storageDriver); err != nil {
		return cfg, err
	}
	return cfg, nil
}

func ValidateObjectStorageConfig(cfg ObjectStorageConfig, storageDriver string) error {
	if !IsProductionEnvironment() {
		return nil
	}
	if ResolveStorageDriver(storageDriver) != StorageDriverPostgres || cfg.Driver != ObjectStorageDriverRustFS {
		return nil
	}
	presignEndpoint := FirstNonEmpty(strings.TrimSpace(os.ExpandEnv(cfg.ExternalEndpoint)), strings.TrimSpace(os.ExpandEnv(cfg.Endpoint)))
	if isBrowserLocalEndpoint(presignEndpoint) {
		return ErrObjectStorageExternalEndpointLoopback
	}
	return nil
}

func IsProductionEnvironment() bool {
	for _, key := range []string{"AGENTS_IM_ENV", "APP_ENV", "GO_ENV", "ENVIRONMENT"} {
		switch strings.ToLower(strings.TrimSpace(os.Getenv(key))) {
		case "prod", "production":
			return true
		}
	}
	return false
}

func tracingConfigFromValues(values map[string]string, current observability.TracingConfig, serviceName string) (observability.TracingConfig, error) {
	cfg := current
	if value := FirstNonEmpty(values["Tracing.Enabled"], values["TracingEnabled"]); strings.TrimSpace(value) != "" {
		enabled, err := strconv.ParseBool(strings.TrimSpace(os.ExpandEnv(value)))
		if err != nil {
			return cfg, err
		}
		cfg.Enabled = enabled
	}
	cfg.ServiceName = FirstNonEmpty(values["Tracing.ServiceName"], values["TracingServiceName"], cfg.ServiceName)
	cfg.Environment = FirstNonEmpty(values["Tracing.Environment"], values["TracingEnv"], cfg.Environment)
	cfg.OTLPEndpoint = FirstNonEmpty(values["Tracing.OTLPEndpoint"], values["Tracing.Endpoint"], values["OTLPEndpoint"], cfg.OTLPEndpoint)
	cfg.Protocol = FirstNonEmpty(values["Tracing.Protocol"], values["OTLPProtocol"], cfg.Protocol)
	if value := FirstNonEmpty(values["Tracing.SamplerRatio"], values["TracingSamplerRatio"]); strings.TrimSpace(value) != "" {
		ratio, err := strconv.ParseFloat(strings.TrimSpace(os.ExpandEnv(value)), 64)
		if err != nil {
			return cfg, err
		}
		cfg.SamplerRatio = ratio
	}
	cfg.TraceUIBaseURL = FirstNonEmpty(values["Tracing.TraceUIBaseURL"], values["TraceUIBaseURL"], cfg.TraceUIBaseURL)
	if value := FirstNonEmpty(values["Tracing.Insecure"], values["TracingInsecure"]); strings.TrimSpace(value) != "" {
		insecure, err := strconv.ParseBool(strings.TrimSpace(os.ExpandEnv(value)))
		if err != nil {
			return cfg, err
		}
		cfg.Insecure = insecure
	}
	return observability.ResolveTracingConfig(cfg, serviceName)
}

// rpcClientConfigSpec 描述某个 RPC 客户端配置的差异点：YAML key 前缀、env 兜底 key、
// 默认 timeout。mail/msg/user 三组 zrpc 客户端配置结构一致，仅这些参数不同，
// 共用 resolveRPCClientConfig，避免逐域复制粘贴。
type rpcClientConfigSpec struct {
	prefix          string
	targetEnvKeys   []string
	endpointEnvKeys []string
	defaultTimeout  int64
}

var (
	mailRPCSpec = rpcClientConfigSpec{
		prefix:          "MailRPC",
		targetEnvKeys:   []string{"AUTH_MAIL_RPC_TARGET", "AGENTS_IM_MAIL_RPC_TARGET", "MAIL_RPC_TARGET"},
		endpointEnvKeys: []string{"AUTH_MAIL_RPC_ENDPOINTS", "AGENTS_IM_MAIL_RPC_ENDPOINTS", "MAIL_RPC_ENDPOINTS"},
		defaultTimeout:  2000,
	}
	msgRPCSpec = rpcClientConfigSpec{
		prefix:          "MsgRPC",
		targetEnvKeys:   []string{"AGENTS_IM_MSG_RPC_TARGET", "MSG_RPC_TARGET"},
		endpointEnvKeys: []string{"AGENTS_IM_MSG_RPC_ENDPOINTS", "MSG_RPC_ENDPOINTS"},
		defaultTimeout:  5000,
	}
	userRPCSpec = rpcClientConfigSpec{
		prefix:          "UserRPC",
		targetEnvKeys:   []string{"AGENTS_IM_USER_RPC_TARGET", "USER_RPC_TARGET"},
		endpointEnvKeys: []string{"AGENTS_IM_USER_RPC_ENDPOINTS", "USER_RPC_ENDPOINTS"},
		defaultTimeout:  5000,
	}
)

// resolveRPCClientConfig 套用 spec 的 env 兜底（target / endpoints）、默认 timeout 与 NonBlock。
// YAML 取到的 Target 经 ExpandEnv 后优先，其次按 spec.targetEnvKeys 顺序兜底。
func resolveRPCClientConfig(cfg zrpc.RpcClientConf, spec rpcClientConfigSpec) zrpc.RpcClientConf {
	targetCandidates := make([]string, 0, len(spec.targetEnvKeys)+1)
	targetCandidates = append(targetCandidates, strings.TrimSpace(os.ExpandEnv(cfg.Target)))
	for _, key := range spec.targetEnvKeys {
		targetCandidates = append(targetCandidates, os.Getenv(key))
	}
	cfg.Target = FirstNonEmpty(targetCandidates...)
	if len(cfg.Endpoints) == 0 {
		endpointCandidates := make([]string, 0, len(spec.endpointEnvKeys))
		for _, key := range spec.endpointEnvKeys {
			endpointCandidates = append(endpointCandidates, os.Getenv(key))
		}
		cfg.Endpoints = brokerListFromValue(FirstNonEmpty(endpointCandidates...))
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = spec.defaultTimeout
	}
	cfg.NonBlock = true
	return cfg
}

// 以下 exported wrapper 保留稳定符号供外部调用与契约守卫使用，委托到 resolveRPCClientConfig。

// ResolveMailRPCConfig 解析邮件 third-rpc 客户端配置；env 兜底 AUTH_MAIL_RPC_TARGET /
// AGENTS_IM_MAIL_RPC_TARGET / MAIL_RPC_TARGET。
func ResolveMailRPCConfig(cfg zrpc.RpcClientConf) zrpc.RpcClientConf {
	return resolveRPCClientConfig(cfg, mailRPCSpec)
}

// ResolveMsgRPCConfig 解析 msg-gateway → messages 客户端配置；env 兜底 MSG_RPC_TARGET /
// AGENTS_IM_MSG_RPC_TARGET。
func ResolveMsgRPCConfig(cfg zrpc.RpcClientConf) zrpc.RpcClientConf {
	return resolveRPCClientConfig(cfg, msgRPCSpec)
}

// ResolveUserRPCConfig 解析读用户资料的 user-rpc 客户端配置；env 兜底 USER_RPC_TARGET /
// AGENTS_IM_USER_RPC_TARGET。
func ResolveUserRPCConfig(cfg zrpc.RpcClientConf) zrpc.RpcClientConf {
	return resolveRPCClientConfig(cfg, userRPCSpec)
}

func brokerListFromValue(value string) []string {
	value = strings.TrimSpace(os.ExpandEnv(value))
	if value == "" {
		return nil
	}
	rawBrokers := strings.Split(value, ",")
	brokers := make([]string, 0, len(rawBrokers))
	for _, broker := range rawBrokers {
		broker = strings.TrimSpace(broker)
		if broker != "" {
			brokers = append(brokers, broker)
		}
	}
	return brokers
}

func isBrowserLocalEndpoint(endpoint string) bool {
	host := endpointHost(endpoint)
	if host == "" {
		return false
	}
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && (ip.IsLoopback() || ip.IsUnspecified())
}

func endpointHost(endpoint string) string {
	endpoint = strings.TrimSpace(os.ExpandEnv(endpoint))
	if endpoint == "" {
		return ""
	}
	if strings.Contains(endpoint, "://") {
		parsed, err := url.Parse(endpoint)
		if err == nil {
			return strings.Trim(parsed.Hostname(), "[]")
		}
	}
	if slash := strings.Index(endpoint, "/"); slash >= 0 {
		endpoint = endpoint[:slash]
	}
	if host, _, err := net.SplitHostPort(endpoint); err == nil {
		return strings.Trim(host, "[]")
	}
	return strings.Trim(endpoint, "[]")
}

// ResolveInt returns current when non-zero, else the first parseable env value.
// Exported so domain config packages moved out of pkg/config can reuse the shared
// env-override parsing instead of duplicating it.
func ResolveInt(current int, envValues ...string) (int, error) {
	if current != 0 {
		return current, nil
	}
	for _, value := range envValues {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		return strconv.Atoi(value)
	}
	return 0, nil
}

// ResolveBool returns the first parseable env value, else current. Exported for
// reuse by domain config packages (see ResolveInt).
func ResolveBool(current bool, envValues ...string) (bool, error) {
	for _, value := range envValues {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		return strconv.ParseBool(value)
	}
	return current, nil
}

func resolveOptionalBool(current *bool, fallback bool, envValues ...string) (*bool, error) {
	for _, value := range envValues {
		parsed, err := parseOptionalBool(value)
		if err != nil {
			return nil, err
		}
		if parsed != nil {
			return parsed, nil
		}
	}
	if current != nil {
		return current, nil
	}
	return boolPtr(fallback), nil
}

func parseOptionalBool(value string) (*bool, error) {
	value = strings.TrimSpace(os.ExpandEnv(value))
	if value == "" {
		return nil, nil
	}
	parsed, err := strconv.ParseBool(value)
	if err != nil {
		return nil, err
	}
	return &parsed, nil
}

func boolPtr(value bool) *bool {
	return &value
}

// ResolveInt64 returns current when non-zero, else the first parseable env value.
// Exported for reuse by domain config packages (see ResolveInt).
func ResolveInt64(current int64, envValues ...string) (int64, error) {
	if current != 0 {
		return current, nil
	}
	for _, value := range envValues {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		return strconv.ParseInt(value, 10, 64)
	}
	return 0, nil
}

func readFlatYAML(path string) (map[string]string, error) {
	values := make(map[string]string)
	if strings.TrimSpace(path) == "" {
		return values, nil
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		return values, err
	}

	var doc yaml.Node
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return values, err
	}
	if len(doc.Content) == 0 {
		return values, nil
	}

	flattenYAML(values, "", doc.Content[0])
	return values, nil
}

func flattenYAML(values map[string]string, prefix string, node *yaml.Node) {
	if node == nil {
		return
	}

	switch node.Kind {
	case yaml.MappingNode:
		for i := 0; i+1 < len(node.Content); i += 2 {
			key := strings.TrimSpace(node.Content[i].Value)
			if key == "" {
				continue
			}
			next := key
			if prefix != "" {
				next = prefix + "." + key
			}
			flattenYAML(values, next, node.Content[i+1])
		}
	case yaml.SequenceNode:
		items := make([]string, 0, len(node.Content))
		for _, item := range node.Content {
			if item.Kind != yaml.ScalarNode {
				continue
			}
			value := strings.TrimSpace(item.Value)
			if value != "" {
				items = append(items, value)
			}
		}
		if prefix != "" {
			values[prefix] = strings.Join(items, ",")
		}
	case yaml.ScalarNode:
		if prefix != "" {
			values[prefix] = strings.TrimSpace(node.Value)
		}
	}
}

// FirstNonEmpty returns the first value that is non-empty after trimming.
// Exported for reuse by domain config packages (see ResolveInt).
func FirstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}
