// Package idgen adapts the shared snowflake generator to the application's
// IDGenerator port, including the messages-specific routing hint.
package idgen

import (
	"context"

	sharedidgen "github.com/wujunhui99/agents_im/pkg/idgen"

	domainerrors "github.com/wujunhui99/agents_im/service/messages/internal/domain/errors"
	domainmodel "github.com/wujunhui99/agents_im/service/messages/internal/domain/model"
)

// message_id routing hint: the highest bit of the 12-bit middle segment is 1 for
// single chat and 0 for group chat, so media and other downstream consumers can
// tell the chat type from the id alone (EPIC #527 §0).
const (
	msgHintSingle = 1
	msgHintGroup  = 0
)

// Generator implements port.IDGenerator over the shared RoutedFlake.
type Generator struct {
	flake *sharedidgen.RoutedFlake
}

// New builds the generator. A nil flake makes the adapter fail loudly rather
// than panic.
func New(flake *sharedidgen.RoutedFlake) *Generator {
	return &Generator{flake: flake}
}

// NextMessageID allocates a message id for the given chat type.
func (g *Generator) NextMessageID(_ context.Context, chatType domainmodel.ChatType) (domainmodel.MessageID, error) {
	if g == nil || g.flake == nil {
		return 0, domainerrors.Internal("message id generator is not configured")
	}
	hint := int64(msgHintGroup)
	if chatType == domainmodel.ChatTypeSingle {
		hint = msgHintSingle
	}
	value, err := g.flake.Next(hint)
	if err != nil {
		return 0, domainerrors.InternalWithCause(err)
	}
	return domainmodel.MessageID(value), nil
}
