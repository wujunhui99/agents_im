package logic

import (
	"context"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/service/identity/rpc/internal/auth/svc"
)

// rejectSuspendedAgent fails closed when svcCtx has no suspension guard and
// rejects owned Agents suspended by owner-quota reconciliation (issue #767).
func rejectSuspendedAgent(ctx context.Context, svcCtx *svc.ServiceContext, accountRef string) error {
	if svcCtx == nil || svcCtx.AgentSuspension == nil {
		return apperror.Internal("agent suspension guard is not configured")
	}
	suspended, err := svcCtx.AgentSuspension.IsAgentSuspended(ctx, accountRef)
	if err != nil {
		return err
	}
	if suspended {
		return apperror.Unauthenticated("agent account is suspended")
	}
	return nil
}
