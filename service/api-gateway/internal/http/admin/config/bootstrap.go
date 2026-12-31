package config

import "strings"

// AdminBootstrapConfig 是 admin-api 启动时幂等确保后台管理员账号的配置
// （#663：从 pkg/config 搬到 admin 域属主，仅本服务消费）。#664：默认值/env 覆盖改用
// go-zero struct tag（default=/env=，env 用裸名 ADMIN_BOOTSTRAP_*）。
// 人类密码登录已移除：管理员通过邮箱验证码登录，配置的邮箱必须能接收邮件；
// 数据库里历史 ADMIN_BOOTSTRAP_PASSWORD 不再被读取或写入。
//
// #704：email 是账号唯一标识。旧部署的 ADMIN_BOOTSTRAP_IDENTIFIER 保留一个发布周期：
// 仅在 Email 未设置时作为兼容来源拼成 "<identifier>@test.local"（与迁移回填的邮箱一致）。
type AdminBootstrapConfig struct {
	Email       string `json:",optional,env=ADMIN_BOOTSTRAP_EMAIL"`
	Identifier  string `json:",optional,env=ADMIN_BOOTSTRAP_IDENTIFIER"`
	DisplayName string `json:",default=管理后台管理员,env=ADMIN_BOOTSTRAP_DISPLAY_NAME"`
}

// BootstrapEmail 返回生效的管理员邮箱：优先 ADMIN_BOOTSTRAP_EMAIL；否则用旧
// ADMIN_BOOTSTRAP_IDENTIFIER 派生 <identifier>@test.local。空串表示禁用 bootstrap。
func (c AdminBootstrapConfig) BootstrapEmail() string {
	if email := strings.TrimSpace(c.Email); email != "" {
		return strings.ToLower(email)
	}
	identifier := strings.TrimSpace(c.Identifier)
	if identifier == "" {
		return ""
	}
	if strings.Contains(identifier, "@") {
		return strings.ToLower(identifier)
	}
	return strings.ToLower(identifier) + "@test.local"
}
