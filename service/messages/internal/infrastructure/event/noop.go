// Package event hosts the messages context's event publisher adapters.
package event

import (
	"context"

	domainevent "github.com/wujunhui99/agents_im/service/messages/internal/domain/event"
)

// NoopPublisher is the Phase 1 EventPublisher: domain events are defined but not
// published yet. Swapping in the transactional outbox publisher (Phase 2) is a
// composition-root change only; use cases already call the port.
type NoopPublisher struct{}

// NewNoopPublisher builds the no-op publisher.
func NewNoopPublisher() *NoopPublisher { return &NoopPublisher{} }

// Publish discards the events.
func (*NoopPublisher) Publish(context.Context, ...domainevent.Event) error { return nil }
