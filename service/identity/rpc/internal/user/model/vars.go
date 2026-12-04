package model

import (
	sharemodel "github.com/wujunhui99/agents_im/pkg/model"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

var ErrNotFound = sqlx.ErrNotFound

// accounts.account_type 的数据库整型取值（smallint），单一来源是 pkg/model，
// 这里只做本域别名，保证既有调用方不 import 顶层 model。（禁止裸数字。）
const (
	AccountTypeAdmin = sharemodel.AccountTypeDBAdmin
	AccountTypeUser  = sharemodel.AccountTypeDBUser
	AccountTypeAgent = sharemodel.AccountTypeDBAgent
	AccountTypeTest  = sharemodel.AccountTypeDBTest
)

// profiles.gender 的数据库整型取值（smallint），单一来源。与 db/migrations/001 一致。
const (
	GenderUnknown int64 = 0
	GenderMale    int64 = 1
	GenderFemale  int64 = 2
	GenderOther   int64 = 3
)
