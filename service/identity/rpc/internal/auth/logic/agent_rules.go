package logic

import (
	"crypto/rand"
	"encoding/base64"
	"strings"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	sharemodel "github.com/wujunhui99/agents_im/pkg/model"
)

// Agent MCP scope 集合（P1 起逐 tool 校验）。注册时按请求写入
// agent_credentials.scopes；未知 scope 直接拒绝，避免写入拼写错误。
var allowedAgentScopes = map[string]struct{}{
	"mcp:message.read":  {},
	"mcp:message.write": {},
	"mcp:group.read":    {},
	"mcp:group.write":   {},
	"mcp:contact.read":  {},
	"mcp:contact.write": {},
	"mcp:media.write":   {},
	"mcp:presence":      {},
	"mcp:agent.invoke":  {},
	"mcp:agent.manage":  {},
}

// defaultAgentScopes 是 P0 注册时授予的默认 scope：消息/联系人/群/媒体/在线状态。
var defaultAgentScopes = []string{
	"mcp:message.read",
	"mcp:message.write",
	"mcp:group.read",
	"mcp:group.write",
	"mcp:contact.read",
	"mcp:contact.write",
	"mcp:media.write",
	"mcp:presence",
}

// normalizeAgentScopes 校验并规范化 scope 列表（去空、去重、保持顺序）。
// 空列表使用默认集合。
func normalizeAgentScopes(requested []string) (string, error) {
	if len(requested) == 0 {
		return strings.Join(defaultAgentScopes, " "), nil
	}
	seen := make(map[string]struct{}, len(requested))
	out := make([]string, 0, len(requested))
	for _, raw := range requested {
		scope := strings.TrimSpace(raw)
		if scope == "" {
			continue
		}
		if _, ok := allowedAgentScopes[scope]; !ok {
			return "", apperror.InvalidArgument("unknown agent scope: " + scope)
		}
		if _, dup := seen[scope]; dup {
			continue
		}
		seen[scope] = struct{}{}
		out = append(out, scope)
	}
	if len(out) == 0 {
		return strings.Join(defaultAgentScopes, " "), nil
	}
	return strings.Join(out, " "), nil
}

// generateAgentClientSecret 生成一次性 client_secret（32 随机字节，base64url）。
// 明文只返回给调用方一次；数据库只存 bcrypt 哈希。
func generateAgentClientSecret() (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", apperror.Internal("generate agent client secret failed")
	}
	return "agts_" + base64.RawURLEncoding.EncodeToString(raw), nil
}

// isAgentKind 报告 account_type DB 值是否为 Agent。
func isAgentKind(accountTypeDB int64) bool {
	return sharemodel.AccountKindForDB(accountTypeDB) == sharemodel.AccountKindAgent
}
