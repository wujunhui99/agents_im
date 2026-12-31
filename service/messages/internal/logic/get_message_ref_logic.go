package logic

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/rpcerror"
	"github.com/wujunhui99/agents_im/service/messages/internal/model"
	"github.com/wujunhui99/agents_im/service/messages/internal/svc"
	"github.com/wujunhui99/agents_im_protocol/msg/v1"

	"github.com/zeromicro/go-zero/core/logx"
)

type GetMessageRefLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
	logx.Logger
}

func NewGetMessageRefLogic(ctx context.Context, svcCtx *svc.ServiceContext) *GetMessageRefLogic {
	return &GetMessageRefLogic{ctx: ctx, svcCtx: svcCtx, Logger: logx.WithContext(ctx)}
}

// GetMessageRef 取一条消息的下载授权引用（EPIC #527 §4）：chat_type / group_id / 私聊对端 /
// 引用的 media_id（content ->> 'mediaId'）。media 编排 GetDownloadURL 用它做链路校验
// （入参 media 必须等于 msg 真正引用的 media）+ 私聊好友 / 群成员判定。
func (l *GetMessageRefLogic) GetMessageRef(in *msg.GetMessageRefRequest) (*msg.GetMessageRefResponse, error) {
	messageIDText, err := resolveMessageRef(l.ctx, l.svcCtx, in.GetServerMsgId())
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	messageID, err := strconv.ParseInt(strings.TrimSpace(messageIDText), 10, 64)
	if err != nil || messageID <= 0 {
		return nil, rpcerror.ToStatus(apperror.InvalidArgument("server_msg_id must be a positive integer"))
	}
	requesterAccountID, err := resolveAccountRef(l.ctx, l.svcCtx, in.GetRequesterAccountId(), "requester_account_id")
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}

	m, err := l.svcCtx.Messages.FindOne(l.ctx, messageID)
	if err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return nil, rpcerror.ToStatus(apperror.NotFound("message not found"))
		}
		return nil, rpcerror.ToStatus(err)
	}

	chatType := model.ConversationTypeString(m.ConversationType)
	resp := &msg.GetMessageRefResponse{
		ChatType: chatType,
		MediaId:  l.publicMediaRef(mediaIDFromContent(m.Content)),
	}
	switch m.ConversationType {
	case model.ConversationTypeGroup:
		resp.GroupId = l.publicGroupRef(m.GroupId)
	case model.ConversationTypeSingle:
		resp.PeerAccountId = l.publicAccountRef(singleChatPeer(m, requesterAccountID))
	}
	return resp, nil
}

// publicAccountRef maps an internal account id to its public id; unknown or
// legacy rows fall back to the internal id (the old query path).
func (l *GetMessageRefLogic) publicAccountRef(internal string) string {
	internal = strings.TrimSpace(internal)
	if internal == "" || l.svcCtx.Directory == nil {
		return internal
	}
	resolved, err := l.svcCtx.Directory.Account(l.ctx, internal)
	if err != nil || resolved.Public == "" {
		return internal
	}
	return resolved.Public
}

func (l *GetMessageRefLogic) publicGroupRef(internal string) string {
	internal = strings.TrimSpace(internal)
	if internal == "" || l.svcCtx.Directory == nil {
		return internal
	}
	resolved, err := l.svcCtx.Directory.Group(l.ctx, internal)
	if err != nil || resolved.Public == "" {
		return internal
	}
	return resolved.Public
}

func (l *GetMessageRefLogic) publicMediaRef(internal string) string {
	internal = strings.TrimSpace(internal)
	if internal == "" || l.svcCtx.Directory == nil {
		return internal
	}
	resolved, err := l.svcCtx.Directory.Media(l.ctx, internal)
	if err != nil || resolved.Public == "" {
		return internal
	}
	return resolved.Public
}

// singleChatPeer 求私聊对端：peer = sender/receiver 中非 requester 的一方。requester 为空或非参与方时
// 回退到消息 receiver（friends 校验仍以 requester 视角执行，由 media 编排层 §4 收口）。
func singleChatPeer(m *model.Messages, requester string) string {
	if requester != "" && requester == m.ReceiverAccountId {
		return m.SenderAccountId
	}
	return m.ReceiverAccountId
}

// mediaIDFromContent 从消息存库 jsonb content 取 mediaId（image / file 两类消息都带此字段）；
// text 等无附件消息返回空串。
func mediaIDFromContent(content string) string {
	var body struct {
		MediaID string `json:"mediaId"`
	}
	if err := json.Unmarshal([]byte(content), &body); err != nil {
		return ""
	}
	return strings.TrimSpace(body.MediaID)
}
