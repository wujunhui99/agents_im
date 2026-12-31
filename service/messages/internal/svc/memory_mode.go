package svc

import (
	"fmt"
	"log"
	"os"
	"strings"

	"github.com/wujunhui99/agents_im/service/messages/internal/config"
	infrarpc "github.com/wujunhui99/agents_im/service/messages/internal/infrastructure/rpc"
	"github.com/wujunhui99/agents_im/service/messages/internal/memoryseed"
	"github.com/wujunhui99/agents_im/service/messages/internal/publicmap"
	"github.com/wujunhui99/agents_im/service/messages/internal/publicmap/memstore"
)

// publicMapBackend is the resolved PublicMap.Backend value.
type publicMapBackend string

const (
	publicMapPostgres publicMapBackend = "postgres"
	publicMapMemory   publicMapBackend = "memory"
)

// resolvePublicMapBackend reads MESSAGES_PUBLICMAP_BACKEND (env overrides yaml)
// and defaults it to the storage backend: memory storage implies the memory
// directory, everything else keeps the Postgres directory. Memory is rejected
// outside memory storage because its ids are synthetic — using them while the
// message rows live in Postgres would hand clients ids that the real database
// cannot resolve.
func resolvePublicMapBackend(cfg config.PublicMapConfig, storage storageBackend) (publicMapBackend, error) {
	raw := strings.TrimSpace(os.Getenv("MESSAGES_PUBLICMAP_BACKEND"))
	if raw == "" {
		raw = strings.TrimSpace(cfg.Backend)
	}
	switch strings.ToLower(raw) {
	case "":
		if storage == backendMemory {
			return publicMapMemory, nil
		}
		return publicMapPostgres, nil
	case string(publicMapPostgres):
		return publicMapPostgres, nil
	case string(publicMapMemory):
		if storage != backendMemory {
			return "", fmt.Errorf("PublicMap.Backend=memory requires Storage.Backend=memory (current storage backend %q)", storage)
		}
		return publicMapMemory, nil
	default:
		return "", fmt.Errorf("PublicMap.Backend %q is not supported (want postgres|memory)", raw)
	}
}

// resolveMemorySeedPath returns the seed file path, letting env trump yaml so a
// benchmark run can mount its seed without editing the deployed config.
func resolveMemorySeedPath(cfg config.PublicMapConfig) string {
	for _, key := range []string{"MESSAGES_MEMORY_SEED_FILE", "MESSAGES_PUBLICMAP_SEED_FILE"} {
		if value := strings.TrimSpace(os.Getenv(key)); value != "" {
			return value
		}
	}
	return strings.TrimSpace(cfg.SeedFile)
}

// memoryRuntime bundles everything the memory storage mode needs from the
// public-id/social side. A nil value means the default Postgres + social-RPC
// wiring.
type memoryRuntime struct {
	directory   *memstore.Directory
	social      *infrarpc.MemorySocial
	seed        *memoryseed.Seed
	seedPath    string
	publicMap   publicMapBackend
	memoryStore bool
}

// buildMemoryRuntime loads the seed once and builds the in-memory directory
// and/or ACL. The seed is loaded whenever either half needs it, so
// Storage.Backend=memory + PublicMap.Backend=postgres still gets a memory ACL.
func buildMemoryRuntime(cfg config.PublicMapConfig, storage storageBackend, publicMap publicMapBackend) (*memoryRuntime, error) {
	needsSeed := storage == backendMemory || publicMap == publicMapMemory
	if !needsSeed {
		return &memoryRuntime{publicMap: publicMap}, nil
	}
	seedPath := resolveMemorySeedPath(cfg)
	seed, err := memoryseed.Load(seedPath)
	if err != nil {
		return nil, err
	}
	runtime := &memoryRuntime{
		seed:        seed,
		seedPath:    seedPath,
		publicMap:   publicMap,
		memoryStore: storage == backendMemory,
	}
	if publicMap == publicMapMemory {
		runtime.directory = memstore.New(seed)
	}
	if storage == backendMemory {
		runtime.social = infrarpc.NewMemorySocial(seed)
	}
	return runtime, nil
}

// logMemoryRuntime is the startup banner for the in-memory halves. It is loud on
// purpose: a production config that accidentally selects memory must be obvious
// in the first lines of the log.
func logMemoryRuntime(runtime *memoryRuntime, storage storageBackend) {
	if runtime == nil {
		return
	}
	if runtime.directory != nil {
		accounts, groups, messages, media := runtime.directory.Counts()
		log.Printf("messages public id directory: memory (seeded accounts=%d groups=%d messages=%d media=%d; unseeded internal ids derive a stable hash id)",
			accounts, groups, messages, media)
	} else {
		log.Printf("messages public id directory: postgres")
	}
	if runtime.social != nil {
		friendships, groups := runtime.social.Counts()
		log.Printf("messages social ACL: memory (friendships=%d groups=%d); social calls disabled", friendships, groups)
		if friendships == 0 && groups == 0 {
			log.Printf("WARNING: messages memory social ACL has no seed data: single-chat and group sends will be rejected; set PublicMap.SeedFile (or MESSAGES_MEMORY_SEED_FILE)")
		}
	} else {
		log.Printf("messages social ACL: groups-rpc/friends-rpc")
	}
	if storage == backendMemory && runtime.publicMap != publicMapMemory {
		log.Printf("WARNING: Storage.Backend=memory with PublicMap.Backend=postgres keeps public-id lookups on PostgreSQL")
	}
}

// newPublicMapEnricher builds the read-side public-id projection. The memory
// directory is a map lookup, so the L1 cache would add overhead without
// removing any I/O; only the Postgres directory keeps the cache.
func newPublicMapEnricher(directory PublicIDDirectory, runtime *memoryRuntime, cacheConfig config.PublicMapCacheConfig) *publicmap.Enricher {
	if runtime != nil && runtime.directory != nil {
		return publicmap.New(directory)
	}
	return publicmap.NewCached(directory, resolvePublicMapCacheConfig(cacheConfig))
}
