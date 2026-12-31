package model

import (
	"context"
	"strings"

	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

// AgentSuspensionModel is the minimal read-only guard for owned Agents that
// were suspended by owner-quota reconciliation (agent_owners.suspended_at).
type AgentSuspensionModel interface {
	// IsAgentSuspended reports whether accountRef (internal account id or agt_
	// public id) is an owned Agent with suspended_at set.
	IsAgentSuspended(ctx context.Context, accountRef string) (bool, error)
}

type defaultAgentSuspensionModel struct {
	conn sqlx.SqlConn
}

// NewAgentSuspensionModel returns the ownership suspension guard over conn.
func NewAgentSuspensionModel(conn sqlx.SqlConn) AgentSuspensionModel {
	return &defaultAgentSuspensionModel{conn: conn}
}

func (m *defaultAgentSuspensionModel) IsAgentSuspended(ctx context.Context, accountRef string) (bool, error) {
	accountRef = strings.TrimSpace(accountRef)
	if accountRef == "" {
		return false, nil
	}
	var suspended bool
	if err := m.conn.QueryRowCtx(ctx, &suspended, `
select exists(
  select 1
  from agent_owners o
  join accounts a on a.account_id = o.agent_account_id
  where (a.account_id = $1 or a.public_id = $1)
    and a.account_type = 2
    and o.suspended_at is not null
)`, accountRef); err != nil {
		return false, err
	}
	return suspended, nil
}
