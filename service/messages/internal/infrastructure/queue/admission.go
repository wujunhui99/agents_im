// Package queue adapts the messages in-process pipeline to the application
// layer's write-path ports (admission, derived-state projection, delivery).
package queue

import (
	"github.com/zeromicro/go-zero/core/logx"

	domainerrors "github.com/wujunhui99/agents_im/service/messages/internal/domain/errors"
	"github.com/wujunhui99/agents_im/service/messages/internal/pipeline"
)

// Admission implements port.Admission over the pipeline's admission queue.
type Admission struct {
	pipe *pipeline.Pipeline
}

// NewAdmission builds the admission adapter. A nil pipeline keeps the historical
// fail-loud behaviour: sends are rejected before anything is written.
func NewAdmission(pipe *pipeline.Pipeline) *Admission {
	return &Admission{pipe: pipe}
}

// Admit rejects the send when the pipeline is saturated or not configured.
func (a *Admission) Admit() error {
	if a == nil || a.pipe == nil {
		return domainerrors.Internal("messages pipeline is not configured")
	}
	if err := a.pipe.CheckAdmission(); err != nil {
		logx.Errorf("send rejected: messages pipeline saturated depth=%d capacity=%d", a.pipe.Depth(), a.pipe.Capacity())
		return domainerrors.Unavailable("message pipeline is saturated, retry later")
	}
	return nil
}
