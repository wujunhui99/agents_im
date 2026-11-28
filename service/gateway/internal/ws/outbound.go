package ws

import (
	"context"
	"errors"
	"log"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/wujunhui99/agents_im/pkg/observability"
	wspb "github.com/wujunhui99/agents_im_protocol/ws/v1"
)

// outboundQueue is the per-connection coalescing buffer for binary frames.
//
// Two lanes keep the priority contract: heartbeat ACKs and errors go to the
// priority lane and are written before ordinary message events. Within a lane
// the enqueue order is preserved, so the client sees message events in the same
// order the gateway produced them.
type outboundQueue struct {
	mu       sync.Mutex
	priority []*wspb.ServerEvent
	normal   []*wspb.ServerEvent
	closed   bool

	// wake is signalled when an ordinary event is enqueued (batch when possible).
	wake chan struct{}
	// urgent is signalled only for the priority lane: a heartbeat ACK / error
	// must not wait for the coalescing window.
	urgent chan struct{}

	lastFlush time.Time
}

func newOutboundQueue() *outboundQueue {
	return &outboundQueue{
		wake:   make(chan struct{}, 1),
		urgent: make(chan struct{}, 1),
	}
}

func (q *outboundQueue) enqueue(events []*wspb.ServerEvent, priority bool) error {
	if len(events) == 0 {
		return nil
	}
	q.mu.Lock()
	if q.closed {
		q.mu.Unlock()
		return errOutboundClosed
	}
	if q.priorityCountLocked()+len(q.normal) >= maxOutboundQueue {
		q.mu.Unlock()
		return errOutboundOverflow
	}
	if priority {
		q.priority = append(q.priority, events...)
	} else {
		q.normal = append(q.normal, events...)
	}
	q.mu.Unlock()

	if priority {
		select {
		case q.urgent <- struct{}{}:
		default:
		}
	}
	select {
	case q.wake <- struct{}{}:
	default:
	}
	return nil
}

// take drains up to max events, priority lane first. The remaining events stay
// buffered for the next flush.
func (q *outboundQueue) take(max int) []*wspb.ServerEvent {
	if max <= 0 {
		max = 1
	}
	q.mu.Lock()
	defer q.mu.Unlock()

	total := q.priorityCountLocked() + len(q.normal)
	if total == 0 {
		return nil
	}
	if total > max {
		total = max
	}
	batch := make([]*wspb.ServerEvent, 0, total)
	takenPriority := min(len(q.priority), total)
	batch = append(batch, q.priority[:takenPriority]...)
	q.priority = q.priority[takenPriority:]
	if remaining := total - len(batch); remaining > 0 {
		batch = append(batch, q.normal[:remaining]...)
		q.normal = q.normal[remaining:]
	}
	return batch
}

func (q *outboundQueue) priorityCountLocked() int {
	return len(q.priority)
}

func (q *outboundQueue) pendingCount() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.priority) + len(q.normal)
}

func (q *outboundQueue) markFlushed(at time.Time) {
	q.mu.Lock()
	q.lastFlush = at
	q.mu.Unlock()
}

func (q *outboundQueue) priorityPending() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.priority)
}

func (q *outboundQueue) close() {
	q.mu.Lock()
	q.closed = true
	q.priority = nil
	q.normal = nil
	q.mu.Unlock()
}

// startOutbound launches the per-connection writer. The writer is the only
// goroutine that writes binary data frames, so frame order is the queue order.
func (c *Connection) startOutbound(ctx context.Context, window time.Duration, maxEvents int) {
	if c == nil || c.outbox == nil {
		return
	}
	go c.outboundLoop(ctx, window, maxEvents)
}

// outboundLoop coalesces queued events into binary frames.
//
// Latency contract: when the connection is idle (no flush happened inside the
// window) the first batch is written immediately. After a flush, further events
// are held until the window elapses, so a fan-out burst turns into one frame per
// window instead of one frame per event. The priority lane wakes the writer
// immediately and is always drained first.
func (c *Connection) outboundLoop(ctx context.Context, window time.Duration, maxEvents int) {
	if window <= 0 {
		window = 10 * time.Millisecond
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-c.outbox.urgent:
		case <-c.outbox.wake:
		}

		for {
			batch := c.outbox.take(maxEvents)
			if len(batch) == 0 {
				break
			}
			if err := c.writeBinaryFrame(batch); err != nil {
				// A failed write means the socket is gone: stop buffering and let
				// the read loop unregister/close the connection.
				c.outbox.close()
				log.Printf("websocket_binary_write_failed connection_id=%s error=%v", c.ID, err)
				_ = c.ws.Close()
				return
			}
			flushedAt := time.Now()
			c.outbox.markFlushed(flushedAt)

			// The priority lane never waits for the window.
			if c.outbox.priorityPending() > 0 {
				continue
			}
			if c.outbox.pendingCount() == 0 {
				break
			}
			wait := window - time.Since(flushedAt)
			if wait <= 0 {
				continue
			}
			timer := time.NewTimer(wait)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-c.outbox.urgent:
				// Heartbeat ACK / error: flush without waiting out the window.
				timer.Stop()
			case <-timer.C:
			}
		}
	}
}

func (c *Connection) writeBinaryFrame(events []*wspb.ServerEvent) error {
	err := c.writeBinaryFrameOnce(events)
	if errors.Is(err, errBinaryFrameTooLarge) && len(events) > 1 {
		// A window batch can exceed the 1 MiB frame cap with large payloads.
		// Split it into two ordered frames instead of dropping the connection.
		middle := len(events) / 2
		if err := c.writeBinaryFrame(events[:middle]); err != nil {
			return err
		}
		return c.writeBinaryFrame(events[middle:])
	}
	return err
}

func (c *Connection) writeBinaryFrameOnce(events []*wspb.ServerEvent) error {
	if c == nil || c.ws == nil {
		return errOutboundClosed
	}
	frame, err := encodeServerFrame(events)
	if err != nil {
		return err
	}

	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	_ = c.ws.SetWriteDeadline(time.Now().Add(defaultWriteWait))
	if err := c.ws.WriteMessage(websocket.BinaryMessage, frame); err != nil {
		return err
	}
	observability.RecordWSFrame("outbound", "pb")
	observability.ObserveWSEventsPerFrame(len(events))
	return nil
}

// enqueueServerEvents is the binary write path shared by delivery events and
// command responses. It never blocks on the socket; the writer goroutine owns
// the actual write.
func (c *Connection) enqueueServerEvents(events []*wspb.ServerEvent, priority bool) error {
	if c == nil || c.outbox == nil {
		return errOutboundClosed
	}
	return c.outbox.enqueue(events, priority)
}

// usesBinary reports whether the connection speaks the protobuf wire format.
func (c *Connection) usesBinary() bool {
	return c != nil && c.binary.Load()
}

// writeResponse sends one command response on the negotiated encoding. Binary
// connections reuse the coalescing queue (heartbeat/error responses jump the
// queue); JSON connections keep the legacy text envelope.
func (c *Connection) writeResponse(resp responseFrame) error {
	if !c.usesBinary() {
		return c.writeJSON(resp)
	}
	event := serverEventFromResponse(resp)
	return c.enqueueServerEvents([]*wspb.ServerEvent{event}, isPriorityResponse(resp))
}

// stopOutbound drops buffered events and stops accepting new ones.
func (c *Connection) stopOutbound() {
	if c == nil || c.outbox == nil {
		return
	}
	c.outbox.close()
}
