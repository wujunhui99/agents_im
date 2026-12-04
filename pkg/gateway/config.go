package gateway

// SessionCacheConfig configures the positive-only jti session validation cache
// shared by both edge services (api-gateway HTTP middleware and msg-gateway WS
// handshake). It is defined here, next to the auth implementation under
// pkg/gateway/auth, so the two services keep identical defaults and env keys.
//
// Both fields can be overridden through env (conf.UseEnv()); TTLMillis=0
// disables the cache (the rollback switch).
type SessionCacheConfig struct {
	// TTLMillis is the maximum reuse window for a positive validation result;
	// default 2000ms, capped at 3000ms. 0/negative disables the cache.
	TTLMillis int `json:",default=2000,env=GATEWAY_SESSION_CACHE_TTL_MS"`
	// MaxEntries bounds the per-process LRU, default 20000; <=0 uses the default.
	MaxEntries int `json:",default=20000,env=GATEWAY_SESSION_CACHE_MAX_ENTRIES"`
}
