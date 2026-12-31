package logic

import (
	"context"
	"strings"

	"github.com/wujunhui99/agents_im/service/messages/internal/svc"
	"github.com/wujunhui99/agents_im_protocol/msg/v1"
)

// enrichPBPublicIDs fills the public_* fields of already-built proto messages
// from their internal id fields. It is the admin/legacy projection counterpart
// of domainMessageToPB (which uses the enriched domain aggregate).
func enrichPBPublicIDs(ctx context.Context, svcCtx *svc.ServiceContext, messages ...*msg.Message) error {
	if len(messages) == 0 || svcCtx == nil || svcCtx.Directory == nil {
		return nil
	}
	accountIDs := make([]string, 0, len(messages)*3)
	groupIDs := make([]string, 0, len(messages))
	messageIDs := make([]string, 0, len(messages))
	for _, m := range messages {
		if m == nil {
			continue
		}
		accountIDs = append(accountIDs, m.GetSenderId(), m.GetReceiverId(), m.GetAgentAccountId())
		groupIDs = append(groupIDs, m.GetGroupId())
		messageIDs = append(messageIDs, m.GetTriggerServerMsgId())
	}
	accounts, err := svcCtx.Directory.AccountPublicIDs(ctx, accountIDs)
	if err != nil {
		return err
	}
	groups, err := svcCtx.Directory.GroupPublicIDs(ctx, groupIDs)
	if err != nil {
		return err
	}
	triggers, err := svcCtx.Directory.MessagePublicIDs(ctx, messageIDs)
	if err != nil {
		return err
	}
	for _, m := range messages {
		if m == nil {
			continue
		}
		if svcCtx.PublicMap != nil {
			m.ConversationId = svcCtx.PublicMap.PublicConversationID(ctx, m.GetConversationId())
		}
		m.PublicServerMsgId = m.GetServerMsgId()
		m.PublicSenderId = publicOrInternal(accounts[strings.TrimSpace(m.GetSenderId())], m.GetSenderId())
		m.PublicReceiverId = publicOrInternal(accounts[strings.TrimSpace(m.GetReceiverId())], m.GetReceiverId())
		m.PublicAgentAccountId = publicOrInternal(accounts[strings.TrimSpace(m.GetAgentAccountId())], m.GetAgentAccountId())
		m.PublicGroupId = publicOrInternal(groups[strings.TrimSpace(m.GetGroupId())], m.GetGroupId())
		m.PublicTriggerServerMsgId = publicOrInternal(triggers[strings.TrimSpace(m.GetTriggerServerMsgId())], m.GetTriggerServerMsgId())
	}
	return nil
}
