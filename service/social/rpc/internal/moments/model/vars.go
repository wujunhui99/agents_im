package model

import (
	"database/sql"
	"time"

	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

var ErrNotFound = sqlx.ErrNotFound

// moments.visibility 的数据库整型取值（smallint），单一来源：
// model 写 SQL、logic 做字符串映射与鉴权都引用此处。与 db/migrations/040 一致。
const (
	VisibilityPublic  int64 = 1
	VisibilityFriends int64 = 2
	VisibilityPrivate int64 = 3
)

// Moment 是 moments 表的一行（软删行不会出现在查询结果里）。
type Moment struct {
	Id         int64        `db:"id"`
	PublicId   string       `db:"public_id"`
	AuthorId   string       `db:"author_id"`
	Content    string       `db:"content"`
	Visibility int64        `db:"visibility"`
	CreatedAt  time.Time    `db:"created_at"`
	UpdatedAt  time.Time    `db:"updated_at"`
	DeletedAt  sql.NullTime `db:"deleted_at"`
}

// MomentMedia 是 moment_media 表的一行（position 为 0-based 顺序）。
type MomentMedia struct {
	MomentId int64 `db:"moment_id"`
	MediaId  int64 `db:"media_id"`
	Position int64 `db:"position"`
}

// MomentComment 是 moment_comments 表的一行。
type MomentComment struct {
	Id        int64        `db:"id"`
	PublicId  string       `db:"public_id"`
	MomentId  int64        `db:"moment_id"`
	AuthorId  string       `db:"author_id"`
	Content   string       `db:"content"`
	CreatedAt time.Time    `db:"created_at"`
	DeletedAt sql.NullTime `db:"deleted_at"`
}

// FeedCursor 是动态流的 keyset 游标：按 (created_at, id) 倒序翻页。
type FeedCursor struct {
	CreatedAt time.Time
	Id        int64
}
