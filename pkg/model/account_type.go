package model

import "strings"

// accounts.account_type 的数据库整型编码（smallint）与逻辑分类。
//
// 历史取值（db/migrations/001 起，语义不得改变）：
//
//	0 = admin（人类）
//	1 = user（人类）
//	2 = agent（Agent）
//	3 = test（人类测试账户）
//
// 所有业务代码必须引用这里的常量，禁止再写裸数字。Agent 身份（issue #704）
// 只新增「逻辑分类」human/agent，不重排既有 smallint，避免误改存量数据。
const (
	AccountTypeDBAdmin int64 = 0
	AccountTypeDBUser  int64 = 1
	AccountTypeDBAgent int64 = 2
	AccountTypeDBTest  int64 = 3
)

// AccountKind 是账号的逻辑分类，用于「同一邮箱 1 个人类 + 1 个 Agent」的唯一性
// 与 JWT typ。它由 account_type 派生，不落库。
type AccountKind string

const (
	AccountKindHuman AccountKind = "human"
	AccountKindAgent AccountKind = "agent"
)

// AccountKindForDB 把 granular account_type 归并为 human/agent。
// admin/user/test 都是人类账号；只有 2（agent）是 Agent。
func AccountKindForDB(accountTypeDB int64) AccountKind {
	if accountTypeDB == AccountTypeDBAgent {
		return AccountKindAgent
	}
	return AccountKindHuman
}

// AccountKindForType 把 transport 字符串类型归并为 human/agent。
func AccountKindForType(accountType AccountType) AccountKind {
	if accountType == AccountTypeAgent {
		return AccountKindAgent
	}
	return AccountKindHuman
}

// NormalizeAccountKind parses the logical account kind used by typed email
// lookups and the Agent API. "human" and "agent" are the canonical values;
// the granular transport types are accepted as aliases for convenience.
func NormalizeAccountKind(value string) (AccountKind, bool) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case string(AccountKindHuman), string(AccountTypeUser), string(AccountTypeAdmin), string(AccountTypeTest):
		return AccountKindHuman, true
	case string(AccountKindAgent):
		return AccountKindAgent, true
	default:
		return "", false
	}
}

// AccountTypeDBValue 把 transport 类型映射为 DB smallint。ok=false 表示非法类型。
func AccountTypeDBValue(accountType AccountType) (int64, bool) {
	switch accountType {
	case AccountTypeAdmin:
		return AccountTypeDBAdmin, true
	case AccountTypeUser:
		return AccountTypeDBUser, true
	case AccountTypeAgent:
		return AccountTypeDBAgent, true
	case AccountTypeTest:
		return AccountTypeDBTest, true
	default:
		return 0, false
	}
}

// AccountTypeFromDB 把 DB smallint 映射回 transport 类型。未知值按 user 处理，
// 与历史读路径保持一致（不因历史脏数据让登录/资料读取整体失败）。
func AccountTypeFromDB(accountTypeDB int64) AccountType {
	switch accountTypeDB {
	case AccountTypeDBAdmin:
		return AccountTypeAdmin
	case AccountTypeDBAgent:
		return AccountTypeAgent
	case AccountTypeDBTest:
		return AccountTypeTest
	default:
		return AccountTypeUser
	}
}
