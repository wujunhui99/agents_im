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

var (
	errEmptyEncodedFrame = errors.New("encoded websocket frame is empty")
	errInvalidOutbound   = errors.New("outbound item is invalid")
)

// outboundItem is one unit of work for the connection writer. Exactly one of
// events or rawFrame is set:
//
//   - events: the writer encodes this batch into one binary ServerFrame. This is
//     the per-connection path used by command responses and by the fallback for
//     batches that cannot be shared (for example a frame over the 1 MiB cap).
//   - rawFrame: an already encoded wire frame (length prefix + protobuf). It is
//     immutable and may be enqueued on many connections at once by the fanout
//     path. The writer writes it as-is and never marshals it again.
type outboundItem struct {
	events      []*wspb.ServerEvent
	rawFrame    []byte
	eventsCount int
}

// outboundQueue is the per-connection coalescing buffer for binary frames.
//
// Two lanes keep the priority contract: heartbeat ACKs and errors go to the
// priority lane and are written before ordinary message events. Within a lane
// the enqueue order is preserved, so the client sees message events in the same
// order the gateway produced them.
type outboundQueue struct {
	mu       sync.Mutex
	priority []outboundItem
	normal   []outboundItem
	// pendingEvents tracks the number of events (not queue items) buffered in
	// both lanes, so the queue cap keeps its original event-based meaning.
	pendingEvents  int
	priorityEvents int
	closed         bool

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
	return q.enqueueItem(outboundItem{events: events, eventsCount: len(events)}, priority)
}

// enqueueEncodedFrame accepts an already encoded, immutable wire frame. The
// frame is shared, not copied: every connection that receives it reads the same
// backing array, so callers must never mutate it after enqueueing.
func (q *outboundQueue) enqueueEncodedFrame(frame []byte, eventCount int, priority bool) error {
	if len(frame) == 0 {
		return errEmptyEncodedFrame
	}
	if eventCount <= 0 {
		return errInvalidOutbound
	}
	return q.enqueueItem(outboundItem{rawFrame: frame, eventsCount: eventCount}, priority)
}

func (q *outboundQueue) enqueueItem(item outboundItem, priority bool) error {
	if item.eventsCount <= 0 {
		return errInvalidOutbound
	}
	if (item.rawFrame == nil) == (len(item.events) == 0) {
		return errInvalidOutbound
	}

	q.mu.Lock()
	if q.closed {
		q.mu.Unlock()
		return errOutboundClosed
	}
	if q.pendingEvents+item.eventsCount > maxOutboundQueue {
		q.mu.Unlock()
		return errOutboundOverflow
	}
	q.pendingEvents += item.eventsCount
	if priority {
		q.priority = append(q.priority, item)
		q.priorityEvents += item.eventsCount
	} else {
		q.normal = append(q.normal, item)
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
//
// Adjacent event-only items are coalesced into one item so a burst still turns
// into one encoded frame per window. Encoded frames from the fanout path are
// written as-is and are never re-encoded or merged (concatenating length-prefixed
// frames would corrupt the wire format); they act as ordering barriers between
// event-only segments.
func (q *outboundQueue) take(max int) []outboundItem {
	return q.takeInto(max, nil)
}

// takeInto is take with a caller-owned destination slice. The writer passes its
// per-connection scratch buffer so a steady fanout stream does not allocate a
// batch slice on every flush. The returned slice may alias dst.
func (q *outboundQueue) takeInto(max int, dst []outboundItem) []outboundItem {
	if max <= 0 {
		max = 1
	}
	q.mu.Lock()
	defer q.mu.Unlock()

	if q.pendingEvents == 0 {
		return nil
	}

	batch := dst[:0]
	budget := max
	for budget > 0 {
		item, ok := q.popNextLocked(&budget)
		if !ok {
			break
		}
		batch = append(batch, item)
	}
	if len(batch) == 0 {
		return nil
	}
	return coalesceOutboundItems(batch)
}

// popNextLocked pops from the priority lane first, then normal. It may split an
// event-only item to honour the event budget; an encoded frame is indivisible,
// so it is taken whole and may overshoot the budget.
func (q *outboundQueue) popNextLocked(budget *int) (outboundItem, bool) {
	lane := &q.priority
	priority := true
	if len(*lane) == 0 {
		lane = &q.normal
		priority = false
	}
	if len(*lane) == 0 {
		return outboundItem{}, false
	}

	item := (*lane)[0]
	if item.rawFrame != nil {
		*lane = popOutboundFront(*lane)
		q.pendingEvents -= item.eventsCount
		if priority {
			q.priorityEvents -= item.eventsCount
		}
		*budget -= item.eventsCount
		return item, true
	}

	if len(item.events) > *budget {
		taken := item.events[:*budget]
		item.events = item.events[*budget:]
		item.eventsCount = len(item.events)
		(*lane)[0] = item
		q.pendingEvents -= len(taken)
		if priority {
			q.priorityEvents -= len(taken)
		}
		*budget = 0
		return outboundItem{events: taken, eventsCount: len(taken)}, true
	}

	*lane = popOutboundFront(*lane)
	q.pendingEvents -= item.eventsCount
	if priority {
		q.priorityEvents -= item.eventsCount
	}
	*budget -= item.eventsCount
	return item, true
}

// popOutboundFront removes the first item and keeps the lane's capacity when it
// becomes empty, so a steady stream of fanout batches does not allocate a new
// queue backing array for every flush. The removed slot is zeroed so the
// backing array does not retain an event batch or frame after it was written.
func popOutboundFront(items []outboundItem) []outboundItem {
	items[0] = outboundItem{}
	if len(items) == 1 {
		return items[:0]
	}
	return items[1:]
}

// coalesceOutboundItems merges adjacent event-only items into one item while
// preserving the position of encoded frames. It always copies the event
// pointers: the input slices may alias a caller-owned batch that another
// connection's queue also references, so appending in place is not safe.
func coalesceOutboundItems(items []outboundItem) []outboundItem {
	if len(items) < 2 {
		return items
	}
	merged := make([]outboundItem, 0, len(items))
	for _, item := range items {
		last := len(merged) - 1
		if item.rawFrame == nil && last >= 0 && merged[last].rawFrame == nil {
			combined := make([]*wspb.ServerEvent, 0, merged[last].eventsCount+item.eventsCount)
			combined = append(combined, merged[last].events...)
			combined = append(combined, item.events...)
			merged[last] = outboundItem{events: combined, eventsCount: len(combined)}
			continue
		}
		merged = append(merged, item)
	}
	return merged
}

func (q *outboundQueue) pendingCount() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.pendingEvents
}

// clearOutboundItems zeroes a drained batch so the writer's scratch buffer does
// not retain event batches or shared frames after they were written.
func clearOutboundItems(items []outboundItem) []outboundItem {
	for i := range items {
		items[i] = outboundItem{}
	}
	return items[:0]
}

func (q *outboundQueue) markFlushed(at time.Time) {
	q.mu.Lock()
	q.lastFlush = at
	q.mu.Unlock()
}

func (q *outboundQueue) priorityPending() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.priorityEvents
}

// nextIsEncodedFrame reports whether the next item to write is already encoded.
// Such an item is a complete coalesced frame from the fanout path, so the
// writer must not add the coalescing window before writing it: waiting could
// only delay it, since encoded frames cannot be merged with each other.
func (q *outboundQueue) nextIsEncodedFrame() bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.priority) > 0 {
		return q.priority[0].rawFrame != nil
	}
	if len(q.normal) > 0 {
		return q.normal[0].rawFrame != nil
	}
	return false
}

func (q *outboundQueue) close() {
	q.mu.Lock()
	q.closed = true
	q.priority = nil
	q.normal = nil
	q.pendingEvents = 0
	q.priorityEvents = 0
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
			batch := c.outbox.takeInto(maxEvents, c.outboundScratch[:0])
			if len(batch) == 0 {
				break
			}
			if err := c.writeOutboundBatch(batch); err != nil {
				// A failed write means the socket is gone: stop buffering and let
				// the read loop unregister/close the connection.
				c.outbox.close()
				log.Printf("websocket_binary_write_failed connection_id=%s error=%v", c.ID, err)
				_ = c.ws.Close()
				return
			}
			// Release the items' frame/event references before reusing the
			// scratch buffer on the next flush.
			c.outboundScratch = clearOutboundItems(batch)
			flushedAt := time.Now()
			c.outbox.markFlushed(flushedAt)

			// The priority lane never waits for the window.
			if c.outbox.priorityPending() > 0 {
				continue
			}
			// An encoded fanout frame is already coalesced; write queued frames
			// back-to-back instead of delaying them by one window each.
			if c.outbox.nextIsEncodedFrame() {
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

// writeOutboundBatch writes one drained batch in order. Event-only items are
// encoded here; raw items are written straight from the shared immutable frame.
func (c *Connection) writeOutboundBatch(items []outboundItem) error {
	for i := range items {
		if items[i].rawFrame != nil {
			if err := c.writeEncodedFrame(items[i].rawFrame, items[i].eventsCount); err != nil {
				return err
			}
			continue
		}
		if err := c.writeBinaryFrame(items[i].events); err != nil {
			return err
		}
	}
	return nil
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
	frame, err := encodeServerFrame(events)
	if err != nil {
		return err
	}
	return c.writeEncodedFrame(frame, len(events))
}

// writeEncodedFrame writes one length-prefixed protobuf frame under the
// connection write lock. The frame may be shared by many connections, so it is
// treated as read-only: gorilla/websocket copies it into the socket write buffer
// and never mutates it.
func (c *Connection) writeEncodedFrame(frame []byte, eventCount int) error {
	if c == nil || c.ws == nil {
		return errOutboundClosed
	}
	if len(frame) == 0 {
		return errEmptyEncodedFrame
	}

	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	_ = c.ws.SetWriteDeadline(time.Now().Add(defaultWriteWait))
	if err := c.ws.WriteMessage(websocket.BinaryMessage, frame); err != nil {
		return err
	}
	observability.RecordWSFrame("outbound", "pb")
	observability.ObserveWSEventsPerFrame(eventCount)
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

// enqueueEncodedFrame enqueues an already encoded, immutable frame. The fanout
// path encodes one frame per identical event set and calls this for every
// binary connection, so N connections share one []byte instead of each doing a
// proto.Marshal in its writer.
func (c *Connection) enqueueEncodedFrame(frame []byte, eventCount int, priority bool) error {
	if c == nil || c.outbox == nil {
		return errOutboundClosed
	}
	return c.outbox.enqueueEncodedFrame(frame, eventCount, priority)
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
