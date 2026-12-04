package queue

import (
	"context"
	"time"

	"github.com/zeromicro/go-zero/core/logx"

	"github.com/wujunhui99/agents_im/pkg/observability"
	domainmodel "github.com/wujunhui99/agents_im/service/msg/rpc/internal/domain/model"
	"github.com/wujunhui99/agents_im/service/msg/rpc/internal/pipeline"
	"github.com/wujunhui99/agents_im/service/msg/rpc/internal/stateapply"
)

// StateProjector implements port.StateProjector: it writes the deferred derived
// state (visibility marker, read pointer, conversation preview) through the
// pipeline's state lane, falling back to a synchronous apply when the lane
// cannot accept the event.
type StateProjector struct {
	pipe    *pipeline.Pipeline
	applier *stateapply.Applier
}

// NewStateProjector builds the projector. Both dependencies may be nil in a
// hand-built service context; the projector then degrades to a no-op for state
// (the pipeline-less send path is already rejected at admission).
func NewStateProjector(pipe *pipeline.Pipeline, applier *stateapply.Applier) *StateProjector {
	return &StateProjector{pipe: pipe, applier: applier}
}

// Project applies one committed message's derived state.
func (p *StateProjector) Project(ctx context.Context, message *domainmodel.Message) {
	if p == nil || message == nil {
		return
	}
	event := pipeline.StateEvent{
		ConversationID: message.ConversationID.String(),
		ChatType:       message.ChatType.String(),
		SenderID:       message.SenderID,
		VisibleUserIDs: message.VisibleUserIDs(),
		Seq:            message.Seq.Int64(),
		ServerMsgID:    message.ID.String(),
		// The preview timestamp keeps the pre-DDD rule: the stored client send
		// time when present, otherwise "now" at projection time.
		SendTime: message.ClientSendTime,
	}
	if event.SendTime.IsZero() {
		event.SendTime = time.Now().UTC()
	}

	if p.pipe != nil {
		if err := p.pipe.EnqueueState(ctx, event); err == nil {
			return
		} else {
			// Correctness must not depend on the pipeline being healthy: apply the
			// idempotent state rows inline.
			logx.WithContext(ctx).Errorf(
				"message persisted but deferred state could not be queued, applying inline conversation_id=%q seq=%d: %v",
				event.ConversationID, event.Seq, err)
		}
	}
	if p.applier == nil {
		return
	}
	observability.RecordMessageStateApply("inline")
	if err := p.applier.ApplyOne(ctx, event); err != nil {
		observability.RecordMessageStateApply("failed")
		logx.WithContext(ctx).Errorf(
			"message persisted but deferred state could not be applied conversation_id=%q seq=%d server_msg_id=%s: %v",
			event.ConversationID, event.Seq, event.ServerMsgID, err)
	}
}
