package config

import (
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

// Passkey 的认证器策略取值。与 WebAuthn 规范的 UserVerificationRequirement /
// ResidentKeyRequirement 对齐；是否真正强制由服务端验证决定，不能只靠前端请求参数。
const (
	PasskeyVerificationPreferred    = "preferred"
	PasskeyVerificationRequired     = "required"
	PasskeyVerificationDiscouraged  = "discouraged"
	PasskeyResidentKeyPreferred     = "preferred"
	PasskeyResidentKeyRequired      = "required"
	PasskeyResidentKeyDiscouraged   = "discouraged"
	DefaultPasskeyChallengeTTL      = 5 * time.Minute
	DefaultPasskeyRPID              = "agtim.xyz"
	DefaultPasskeyRPName            = "Agents IM"
	DefaultPasskeyOrigin            = "https://agtim.xyz"
	envPasskeyEnabled               = "PASSKEY_ENABLED"
	envPasskeyRPID                  = "PASSKEY_RP_ID"
	envPasskeyRPName                = "PASSKEY_RP_NAME"
	envPasskeyOrigins               = "PASSKEY_ORIGINS"
	envPasskeyChallengeTTL          = "PASSKEY_CHALLENGE_TTL"
	envPasskeyRequireUV             = "PASSKEY_REQUIRE_USER_VERIFICATION"
	envPasskeyResidentKey           = "PASSKEY_RESIDENT_KEY"
	passkeyChallengeTTLMax          = 15 * time.Minute
	passkeyChallengeTTLMin          = 30 * time.Second
	passkeyCredentialNameDefaultMax = 120
)

// PasskeyConfig 是 Passkey/WebAuthn 的 RP 配置。默认关闭，且默认只信任生产
// 页面 Origin；UAT 必须通过环境变量覆盖 RP ID / Origins，不能复用生产 RP。
type PasskeyConfig struct {
	Enabled                 bool
	RPID                    string
	RPName                  string
	Origins                 []string
	ChallengeTTL            time.Duration
	RequireUserVerification string
	ResidentKey             string
}

// DefaultPasskeyConfig 返回安全默认值：功能关闭、生产 RP、仅生产 Origin。
func DefaultPasskeyConfig() PasskeyConfig {
	return PasskeyConfig{
		Enabled:                 false,
		RPID:                    DefaultPasskeyRPID,
		RPName:                  DefaultPasskeyRPName,
		Origins:                 []string{DefaultPasskeyOrigin},
		ChallengeTTL:            DefaultPasskeyChallengeTTL,
		RequireUserVerification: PasskeyVerificationPreferred,
		ResidentKey:             PasskeyResidentKeyPreferred,
	}
}

// LoadPasskeyConfigFromEnv 从环境变量读取并解析 Passkey 配置。未设置的项使用默认值；
// 显式设置但非法的值返回错误（fail fast），不会静默回退到不安全配置。
func LoadPasskeyConfigFromEnv(getenv func(string) string) (PasskeyConfig, error) {
	cfg := DefaultPasskeyConfig()
	if getenv == nil {
		getenv = os.Getenv
	}

	if raw := strings.TrimSpace(getenv(envPasskeyEnabled)); raw != "" {
		enabled, err := strconv.ParseBool(raw)
		if err != nil {
			return PasskeyConfig{}, fmt.Errorf("parse %s: %w", envPasskeyEnabled, err)
		}
		cfg.Enabled = enabled
	}
	if raw := strings.TrimSpace(getenv(envPasskeyRPID)); raw != "" {
		cfg.RPID = raw
	}
	if raw := strings.TrimSpace(getenv(envPasskeyRPName)); raw != "" {
		cfg.RPName = raw
	}
	if raw := strings.TrimSpace(getenv(envPasskeyOrigins)); raw != "" {
		origins := make([]string, 0, 2)
		for _, item := range strings.Split(raw, ",") {
			if trimmed := strings.TrimSpace(item); trimmed != "" {
				origins = append(origins, trimmed)
			}
		}
		if len(origins) == 0 {
			return PasskeyConfig{}, fmt.Errorf("%s must contain at least one origin", envPasskeyOrigins)
		}
		cfg.Origins = origins
	}
	if raw := strings.TrimSpace(getenv(envPasskeyChallengeTTL)); raw != "" {
		ttl, err := time.ParseDuration(raw)
		if err != nil {
			return PasskeyConfig{}, fmt.Errorf("parse %s: %w", envPasskeyChallengeTTL, err)
		}
		cfg.ChallengeTTL = ttl
	}
	if raw := strings.TrimSpace(getenv(envPasskeyRequireUV)); raw != "" {
		cfg.RequireUserVerification = strings.ToLower(raw)
	}
	if raw := strings.TrimSpace(getenv(envPasskeyResidentKey)); raw != "" {
		cfg.ResidentKey = strings.ToLower(raw)
	}
	if err := cfg.Validate(); err != nil {
		return PasskeyConfig{}, err
	}
	return cfg, nil
}

// Validate 检查 RP ID / Origin 的一致性与安全边界。功能关闭时只校验可解析，
// 避免一个未启用的实验配置阻塞整个 identity-rpc 启动。
func (c PasskeyConfig) Validate() error {
	if strings.TrimSpace(c.RPID) == "" {
		return fmt.Errorf("passkey RP ID is required")
	}
	if err := validateRPID(c.RPID); err != nil {
		return err
	}
	if strings.ContainsAny(c.RPID, "/:?#") {
		return fmt.Errorf("passkey RP ID must be a bare domain, got %q", c.RPID)
	}
	if len(c.Origins) == 0 {
		return fmt.Errorf("passkey origins are required")
	}
	for _, origin := range c.Origins {
		if err := validatePasskeyOrigin(origin, c.RPID); err != nil {
			return err
		}
	}
	if c.ChallengeTTL < passkeyChallengeTTLMin || c.ChallengeTTL > passkeyChallengeTTLMax {
		return fmt.Errorf("passkey challenge TTL must be between %s and %s", passkeyChallengeTTLMin, passkeyChallengeTTLMax)
	}
	switch c.RequireUserVerification {
	case PasskeyVerificationPreferred, PasskeyVerificationRequired, PasskeyVerificationDiscouraged:
	default:
		return fmt.Errorf("invalid passkey user verification requirement %q", c.RequireUserVerification)
	}
	switch c.ResidentKey {
	case PasskeyResidentKeyPreferred, PasskeyResidentKeyRequired, PasskeyResidentKeyDiscouraged:
	default:
		return fmt.Errorf("invalid passkey resident key requirement %q", c.ResidentKey)
	}
	return nil
}

func validateRPID(rpID string) error {
	if strings.Contains(rpID, "://") {
		return fmt.Errorf("passkey RP ID must not include a scheme")
	}
	if strings.HasPrefix(rpID, ".") || strings.HasSuffix(rpID, ".") {
		return fmt.Errorf("passkey RP ID must not start or end with a dot")
	}
	for _, label := range strings.Split(rpID, ".") {
		if label == "" || strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-") {
			return fmt.Errorf("invalid passkey RP ID %q", rpID)
		}
	}
	return nil
}

func validatePasskeyOrigin(origin, rpID string) error {
	parsed, err := url.Parse(origin)
	if err != nil {
		return fmt.Errorf("parse passkey origin %q: %w", origin, err)
	}
	if parsed.Scheme == "" || parsed.Host == "" {
		return fmt.Errorf("passkey origin %q must be an absolute origin", origin)
	}
	if parsed.Path != "" && parsed.Path != "/" {
		return fmt.Errorf("passkey origin %q must not include a path", origin)
	}
	if parsed.RawQuery != "" || parsed.Fragment != "" {
		return fmt.Errorf("passkey origin %q must not include query or fragment", origin)
	}
	host := parsed.Hostname()
	if parsed.Scheme != "https" {
		// 仅本地开发允许 http://localhost / 127.0.0.1。
		if parsed.Scheme != "http" || !isLoopbackHost(host) {
			return fmt.Errorf("passkey origin %q must use https", origin)
		}
	}
	if !originMatchesRPID(host, rpID) {
		return fmt.Errorf("passkey origin host %q is not allowed by RP ID %q", host, rpID)
	}
	return nil
}

func isLoopbackHost(host string) bool {
	return host == "localhost" || host == "127.0.0.1" || host == "::1"
}

// originMatchesRPID 实现 WebAuthn 的 RP ID 后缀规则：Origin host 必须等于 RP ID
// 或是它的子域。不能反过来（RP ID 不能比 Origin 更具体），否则凭证会被错误关联。
func originMatchesRPID(host, rpID string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	rpID = strings.ToLower(strings.TrimSuffix(rpID, "."))
	return host == rpID || strings.HasSuffix(host, "."+rpID)
}

// PasskeyOriginHost 返回配置 Origin 的 host（用于日志/诊断，不含 query）。
func PasskeyOriginHost(origin string) string {
	parsed, err := url.Parse(origin)
	if err != nil {
		return ""
	}
	return parsed.Host
}
