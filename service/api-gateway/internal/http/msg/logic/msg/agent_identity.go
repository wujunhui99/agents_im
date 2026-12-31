package msg

import (
	"context"
	"strings"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/ctxuser"
	"github.com/wujunhui99/agents_im/pkg/rpcerror"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/msg/svc"
	userpb "github.com/wujunhui99/agents_im_protocol/user/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// lookupPairedAgent resolves the authenticated human's paired Agent through
// identity-rpc using the existing same-email pairing rule (the same lookup the
// mail BFF uses). Agent tokens are rejected outright and a client-supplied agent
// id is never trusted. A human without a paired Agent returns (nil, nil).
func lookupPairedAgent(ctx context.Context, svcCtx *svc.ServiceContext) (*userpb.UserEntity, error) {
	if ctxuser.IsAgent(ctx) {
		return nil, apperror.Forbidden("human account required")
	}
	userID, err := ctxuser.UserID(ctx)
	if err != nil {
		return nil, err
	}
	if svcCtx == nil || svcCtx.Users == nil || svcCtx.Accounts == nil {
		return nil, apperror.ServiceUnavailable("identity service is unavailable")
	}
	resp, err := svcCtx.Users.GetUserByID(ctx, &userpb.GetUserByIDRequest{UserId: userID})
	if err != nil {
		return nil, rpcerror.FromStatus(err)
	}
	if resp == nil || resp.GetUser() == nil {
		return nil, apperror.ServiceUnavailable("identity service returned an invalid response")
	}
	human := resp.GetUser()
	if strings.EqualFold(strings.TrimSpace(human.GetAccountType()), ctxuser.AccountTypeAgent) {
		return nil, apperror.Forbidden("human account required")
	}
	email := strings.TrimSpace(human.GetEmail())
	if email == "" {
		return nil, apperror.Internal("account email is unavailable")
	}
	agentResp, err := svcCtx.Accounts.GetAccountByEmail(ctx, &userpb.GetAccountByEmailRequest{
		Email:       email,
		AccountType: ctxuser.AccountTypeAgent,
	})
	if err != nil {
		if status.Code(err) == codes.NotFound {
			return nil, nil
		}
		return nil, rpcerror.FromStatus(err)
	}
	if agentResp == nil || agentResp.GetUser() == nil {
		return nil, nil
	}
	agent := agentResp.GetUser()
	if strings.TrimSpace(agent.GetUserId()) == "" {
		return nil, apperror.ServiceUnavailable("identity service returned an invalid agent account")
	}
	if kind := strings.TrimSpace(agent.GetAccountType()); kind != "" && !strings.EqualFold(kind, ctxuser.AccountTypeAgent) {
		return nil, apperror.ServiceUnavailable("identity service returned a non-agent account for the paired agent")
	}
	return agent, nil
}

// resolvePairedAgent requires a paired Agent and fails visibly when the human
// has none (paired-Agent chat routes must not run unpaired).
func resolvePairedAgent(ctx context.Context, svcCtx *svc.ServiceContext) (*userpb.UserEntity, error) {
	agent, err := lookupPairedAgent(ctx, svcCtx)
	if err != nil {
		return nil, err
	}
	if agent == nil {
		return nil, apperror.Forbidden("no paired agent found for this human account")
	}
	return agent, nil
}

// isPairedAgentRef reports whether ref identifies the paired Agent by its
// internal account id or its public agt_ id.
func isPairedAgentRef(agent *userpb.UserEntity, ref string) bool {
	ref = strings.TrimSpace(ref)
	if ref == "" || agent == nil {
		return false
	}
	if id := strings.TrimSpace(agent.GetUserId()); id != "" && ref == id {
		return true
	}
	if id := strings.TrimSpace(agent.GetPublicUserId()); id != "" && ref == id {
		return true
	}
	return false
}

// validateAgentConversationID enforces the agent-scoped boundary before the
// request reaches msg-rpc. Only explicit single:<a>:<b> and group:<id>
// conversation ids are addressable (opaque/arbitrary ids are rejected), and a
// single-chat id must include the paired Agent. Group membership is verified
// additionally by msg-rpc through groups-rpc with the paired Agent as requester.
func validateAgentConversationID(raw string, agent *userpb.UserEntity) error {
	id := strings.TrimSpace(raw)
	if id == "" {
		return apperror.InvalidArgument("conversation_id is required")
	}
	switch {
	case strings.HasPrefix(id, "single:"):
		parts := strings.Split(id, ":")
		if len(parts) != 3 || strings.TrimSpace(parts[1]) == "" || strings.TrimSpace(parts[2]) == "" {
			return apperror.InvalidArgument("conversation_id must be a single or group conversation")
		}
		if !isPairedAgentRef(agent, parts[1]) && !isPairedAgentRef(agent, parts[2]) {
			return apperror.Forbidden("conversation does not belong to the paired agent")
		}
		return nil
	case strings.HasPrefix(id, "group:"):
		if strings.TrimSpace(strings.TrimPrefix(id, "group:")) == "" {
			return apperror.InvalidArgument("conversation_id must be a single or group conversation")
		}
		return nil
	default:
		return apperror.InvalidArgument("conversation_id must be a single or group conversation")
	}
}
