package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestIdentityRPCConfigExamplesUseResourceRPCEndpointLists(t *testing.T) {
	for _, path := range []string{
		filepath.Join("..", "..", "etc", "identity-rpc.yaml"),
		filepath.Join("..", "..", "deploy", "k8s", "etc", "identity-rpc.yaml"),
	} {
		t.Run(path, func(t *testing.T) {
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("read config: %v", err)
			}
			var data map[string]any
			if err := yaml.Unmarshal(raw, &data); err != nil {
				t.Fatalf("parse config: %v", err)
			}
			resourceRPC, ok := data["ResourceRPC"].(map[string]any)
			if !ok {
				t.Fatalf("ResourceRPC section is required")
			}
			endpoints, ok := resourceRPC["Endpoints"].([]any)
			if !ok || len(endpoints) == 0 {
				t.Fatalf("ResourceRPC.Endpoints must be a non-empty YAML list")
			}
			for i, endpoint := range endpoints {
				value, ok := endpoint.(string)
				if !ok || strings.TrimSpace(value) == "" {
					t.Fatalf("ResourceRPC.Endpoints[%d] must be a non-empty string", i)
				}
			}
		})
	}
}

func TestResolveObjectStorageConfigAllowsExternalHTTPSWithInternalHTTP(t *testing.T) {
	t.Setenv("OBJECT_STORAGE_USE_SSL", "")
	t.Setenv("AGENTS_IM_OBJECT_STORAGE_USE_SSL", "")
	t.Setenv("OBJECT_STORAGE_EXTERNAL_USE_SSL", "")
	t.Setenv("AGENTS_IM_OBJECT_STORAGE_EXTERNAL_USE_SSL", "")

	externalUseSSL := true
	cfg, err := ResolveObjectStorageConfig(ObjectStorageConfig{
		Driver:           ObjectStorageDriverRustFS,
		Endpoint:         "127.0.0.1:9000",
		ExternalEndpoint: "storage.example.com",
		Bucket:           "agents-im-media",
		Region:           "us-east-1",
		UseSSL:           false,
		ExternalUseSSL:   &externalUseSSL,
		AccessKeyID:      "unit-test-access-key",
		SecretAccessKey:  "unit-test-secret-key",
	}, StorageDriverPostgres)
	if err != nil {
		t.Fatalf("resolve object storage config: %v", err)
	}
	if cfg.UseSSL {
		t.Fatal("internal object storage UseSSL should remain false")
	}
	if cfg.ExternalUseSSL == nil || !*cfg.ExternalUseSSL {
		t.Fatalf("external presign UseSSL = %v, want true", cfg.ExternalUseSSL)
	}
}

// TestResolveObjectStorageConfigCanonicalizesLegacyDrivers 旧値 minio/s3 归一化到 rustfs（#569 切换期兼容）。
func TestResolveObjectStorageConfigCanonicalizesLegacyDrivers(t *testing.T) {
	for _, legacy := range []string{"minio", "s3", "RustFS"} {
		cfg, err := ResolveObjectStorageConfig(ObjectStorageConfig{
			Driver:          legacy,
			Endpoint:        "127.0.0.1:9000",
			AccessKeyID:     "k",
			SecretAccessKey: "s",
		}, StorageDriverPostgres)
		if err != nil {
			t.Fatalf("driver %q: %v", legacy, err)
		}
		if cfg.Driver != ObjectStorageDriverRustFS {
			t.Fatalf("driver %q canonicalized to %q, want %q", legacy, cfg.Driver, ObjectStorageDriverRustFS)
		}
	}
}

func TestResolveObjectStorageConfigDefaultsExternalEndpointToHTTPSWhenSplitFromInternal(t *testing.T) {
	t.Setenv("OBJECT_STORAGE_USE_SSL", "")
	t.Setenv("AGENTS_IM_OBJECT_STORAGE_USE_SSL", "")
	t.Setenv("OBJECT_STORAGE_EXTERNAL_USE_SSL", "")
	t.Setenv("AGENTS_IM_OBJECT_STORAGE_EXTERNAL_USE_SSL", "")

	cfg, err := ResolveObjectStorageConfig(ObjectStorageConfig{
		Driver:           ObjectStorageDriverRustFS,
		Endpoint:         "127.0.0.1:9000",
		ExternalEndpoint: "storage.example.com",
		Bucket:           "agents-im-media",
		Region:           "us-east-1",
		UseSSL:           false,
		AccessKeyID:      "unit-test-access-key",
		SecretAccessKey:  "unit-test-secret-key",
	}, StorageDriverPostgres)
	if err != nil {
		t.Fatalf("resolve object storage config: %v", err)
	}
	if cfg.UseSSL {
		t.Fatal("internal object storage UseSSL should remain false")
	}
	if cfg.ExternalUseSSL == nil || !*cfg.ExternalUseSSL {
		t.Fatalf("split external object storage endpoint should default ExternalUseSSL to true, got %v", cfg.ExternalUseSSL)
	}
}

func TestResolveRedisAndPresenceConfigFromEnv(t *testing.T) {
	t.Setenv("REDIS_ADDR", "127.0.0.1:6390")
	t.Setenv("REDIS_PASSWORD", "env-dev-only")
	t.Setenv("REDIS_DB", "3")
	t.Setenv("PRESENCE_DRIVER", "redis")
	t.Setenv("PRESENCE_TTL_SECONDS", "75")
	t.Setenv("PRESENCE_KEY_PREFIX", "agents_im:env_presence")

	redisConfig, err := ResolveRedisConfig(RedisConfig{})
	if err != nil {
		t.Fatalf("resolve redis config: %v", err)
	}
	if redisConfig.Addr != "127.0.0.1:6390" || redisConfig.Password != "env-dev-only" || redisConfig.DB != 3 {
		t.Fatalf("redis env config mismatch: %+v", redisConfig)
	}

	presenceConfig, err := ResolvePresenceConfig(PresenceConfig{})
	if err != nil {
		t.Fatalf("resolve presence config: %v", err)
	}
	if presenceConfig.Driver != PresenceDriverRedis || presenceConfig.HeartbeatTTLSeconds != 75 || presenceConfig.KeyPrefix != "agents_im:env_presence" {
		t.Fatalf("presence env config mismatch: %+v", presenceConfig)
	}
}

func TestLoadMessageTransferConfig(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "msgtransfer.yaml")
	err := os.WriteFile(configPath, []byte(`
Name: msgtransfer-test
WorkerID: worker-a
DryRun: true
StorageDriver: postgres
DataSource: postgres://example.invalid/agents_im
Consumer:
  Driver: memory
  Topic: message.accepted.test
  Group: transfer-test
Dispatcher:
  Driver: noop
Worker:
  PollIntervalMillis: 25
  RetryBackoffMillis: 250
  MaxAttempts: 3
Observability:
  Enabled: true
  Host: 127.0.0.1
  Port: 18085
Kafka:
  Enabled: true
  Brokers: redpanda.test:9092,redpanda2.test:9092
  Workers: 4
  Redis:
    Addr: redis.test:6379
    Password: kafka-redis-pass
    DB: 2
`), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	cfg, err := LoadMessageTransferConfig(configPath)
	if err != nil {
		t.Fatalf("load message transfer config: %v", err)
	}
	if cfg.Name != "msgtransfer-test" || cfg.WorkerID != "worker-a" || !cfg.DryRun {
		t.Fatalf("basic transfer config mismatch: %+v", cfg)
	}
	if cfg.StorageDriver != StorageDriverPostgres || cfg.DataSource != "postgres://example.invalid/agents_im" {
		t.Fatalf("storage config mismatch: %+v", cfg)
	}
	if cfg.Consumer.Driver != TransferConsumerMemory || cfg.Consumer.Topic != "message.accepted.test" || cfg.Consumer.Group != "transfer-test" {
		t.Fatalf("consumer config mismatch: %+v", cfg.Consumer)
	}
	if cfg.Dispatcher.Driver != TransferDispatcherNoop {
		t.Fatalf("dispatcher config mismatch: %+v", cfg.Dispatcher)
	}
	if cfg.Worker.PollIntervalMillis != 25 || cfg.Worker.RetryBackoffMillis != 250 || cfg.Worker.MaxAttempts != 3 {
		t.Fatalf("worker config mismatch: %+v", cfg.Worker)
	}
	if !cfg.Kafka.Enabled || cfg.Kafka.Brokers != "redpanda.test:9092,redpanda2.test:9092" || cfg.Kafka.Workers != 4 {
		t.Fatalf("kafka config mismatch: %+v", cfg.Kafka)
	}
	if cfg.Kafka.Redis.Addr != "redis.test:6379" || cfg.Kafka.Redis.Password != "kafka-redis-pass" || cfg.Kafka.Redis.DB != 2 {
		t.Fatalf("kafka redis config mismatch: %+v", cfg.Kafka.Redis)
	}
	if got := KafkaBrokerList(cfg.Kafka.Brokers); len(got) != 2 || got[0] != "redpanda.test:9092" {
		t.Fatalf("kafka broker list mismatch: %v", got)
	}
	if !cfg.Observability.Enabled || cfg.Observability.Host != "127.0.0.1" || cfg.Observability.Port != 18085 {
		t.Fatalf("observability config mismatch: %+v", cfg.Observability)
	}
}

func TestResolveMessageTransferConsumerDriverSupportsOutbox(t *testing.T) {
	t.Setenv("MESSAGE_TRANSFER_CONSUMER_DRIVER", "")

	for _, value := range []string{"outbox", "postgres_outbox", "postgres-outbox"} {
		if got := ResolveTransferConsumerDriver(value); got != TransferConsumerOutbox {
			t.Fatalf("ResolveTransferConsumerDriver(%q) = %q, want %q", value, got, TransferConsumerOutbox)
		}
	}
}
