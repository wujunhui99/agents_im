package logic

import (
	"crypto/rand"
	"encoding/base64"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	mcpscope "github.com/wujunhui99/agents_im/pkg/mcp/scope"
	sharemodel "github.com/wujunhui99/agents_im/pkg/model"
)

// Agent MCP scope 集合与默认集合的唯一来源是 pkg/mcp/scope（OAuth AS 与 MCP
// Gateway 共用同一份注册表）。register/rotate 只做一次薄包装。
// normalizeAgentScopes 校验并规范化 scope 列表（去空、去重、保持顺序）。
// 空列表使用默认集合。
func normalizeAgentScopes(requested []string) (string, error) {
	return mcpscope.NormalizeRequested(requested, mcpscope.DefaultAgentScopes)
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
