package config

// Config 是 organization 域（social-rpc 的第三个子域）的配置。
//
// 成员上限的「硬顶」与默认值放在配置里，而不是写死在代码：运维可以把
// MaxMembersHardCap 调大，但任何组织都不能超过它；DefaultMaxMembers 是
// 创建组织不传 max_members 时使用的默认值（需求默认 200）。
type Config struct {
	DataSource string `json:",optional"`
	// DefaultMaxMembers 创建组织时的默认成员上限。
	DefaultMaxMembers int `json:",optional"`
	// MaxMembersHardCap 单组织成员上限的绝对硬顶（含 owner）。
	MaxMembersHardCap int `json:",optional"`
}
