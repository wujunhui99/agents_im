package model

import (
	"context"
	"encoding/json"

	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

// AuditRecord is one append-only agent_social_audit row.
type AuditRecord struct {
	Action           string
	ActorAccountID   string
	SubjectAccountID string
	OrgID            *int64
	Detail           map[string]any
}

// AuditModel writes append-only social/org audit rows (migration 052).
type AuditModel interface {
	WithSession(session sqlx.Session) AuditModel
	InsertAudit(ctx context.Context, record AuditRecord) error
}

type customAuditModel struct {
	conn sqlx.SqlConn
}

func NewAuditModel(conn sqlx.SqlConn) AuditModel {
	return &customAuditModel{conn: conn}
}

func (m *customAuditModel) WithSession(session sqlx.Session) AuditModel {
	return &customAuditModel{conn: sqlx.NewSqlConnFromSession(session)}
}

func (m *customAuditModel) InsertAudit(ctx context.Context, record AuditRecord) error {
	detail := record.Detail
	if detail == nil {
		detail = map[string]any{}
	}
	encoded, err := json.Marshal(detail)
	if err != nil {
		return err
	}
	_, err = m.conn.ExecCtx(ctx, `
insert into agent_social_audit (action, actor_account_id, subject_account_id, org_id, detail)
values ($1, $2, $3, $4, $5::jsonb)`, record.Action, record.ActorAccountID, record.SubjectAccountID, record.OrgID, string(encoded))
	return err
}
