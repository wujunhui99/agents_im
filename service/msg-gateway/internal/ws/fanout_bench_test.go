package ws

import (
	"encoding/json"
	"fmt"
	"runtime"
	"testing"
	"time"

	"github.com/wujunhui99/agents_im/pkg/gateway/delivery"
	wspb "github.com/wujunhui99/agents_im_protocol/ws/v1"
)

// fanoutSink is a no-copy mock writer: it records that a frame was written
// without retaining or copying its bytes. The shared-frame benchmark therefore
// measures encoding/allocation costs, not memory bandwidth.
type fanoutSink struct {
	frames int
	bytes  int
	last   byte
}

func (s *fanoutSink) write(frame []byte) {
	s.frames++
	s.bytes += len(frame)
	if len(frame) > 0 {
		s.last ^= frame[len(frame)-1]
	}
}

func benchmarkDeliveryEvents(count int) []delivery.Event {
	events := make([]delivery.Event, count)
	for i := range events {
		events[i] = delivery.NewMessageEvent(delivery.EventMessageReceived, delivery.Message{
			ServerMsgID:    fmt.Sprintf("msg_%06d", i),
			ClientMsgID:    fmt.Sprintf("cmid_%06d", i),
			ConversationID: "group:fanout-bench",
			Seq:            int64(i + 1),
			SenderID:       "usr_sender",
			GroupID:        "fanout-bench",
			ChatType:       "group",
			ContentType:    "text",
			Content:        fmt.Sprintf(`{"text":"fanout benchmark payload %06d"}`, i),
			SendTime:       1730000000000,
			CreatedAt:      1730000000000,
		})
	}
	return events
}

func benchmarkServerEvents(events []delivery.Event) []*wspb.ServerEvent {
	protoEvents := make([]*wspb.ServerEvent, len(events))
	for i := range events {
		protoEvents[i] = serverEventFromDelivery(events[i])
	}
	return protoEvents
}

func reportFanoutMetrics(b *testing.B, connections, eventCount int, elapsed time.Duration, sink *fanoutSink) {
	b.Helper()
	seconds := elapsed.Seconds()
	if seconds <= 0 {
		seconds = 1e-9
	}
	messages := connections * eventCount * b.N
	b.ReportMetric(float64(messages)/seconds, "msg/s")
	b.ReportMetric(float64(sink.frames)/float64(b.N), "frames/op")
	b.ReportMetric(float64(sink.bytes)/float64(b.N), "wire-B/op")
}

// BenchmarkFanoutEncode compares the three fanout encodings requested for issue
// #704:
//
//   - naive-json: per connection, json.Marshal every event and write it;
//   - per-conn-pb: per connection, encode one ServerFrame and write it;
//   - shared-pb: encode one ServerFrame once, then write the same []byte to
//     every connection (the production fanout fast path).
//
// Each benchmark iteration is one fanout wave to `connections` connections with
// `events` events each. msg/s is derived from the wave size and measured time.
func BenchmarkFanoutEncode(b *testing.B) {
	for _, connections := range []int{100, 500, 1000} {
		for _, eventCount := range []int{1, 16, 128} {
			events := benchmarkDeliveryEvents(eventCount)
			protoEvents := benchmarkServerEvents(events)

			b.Run(fmt.Sprintf("connections=%d/events=%d/naive-json", connections, eventCount), func(b *testing.B) {
				sink := &fanoutSink{}
				b.ReportAllocs()
				b.ResetTimer()
				started := time.Now()
				for i := 0; i < b.N; i++ {
					for conn := 0; conn < connections; conn++ {
						for e := range events {
							raw, err := json.Marshal(events[e])
							if err != nil {
								b.Fatalf("marshal JSON event: %v", err)
							}
							sink.write(raw)
						}
					}
				}
				reportFanoutMetrics(b, connections, eventCount, time.Since(started), sink)
				runtime.KeepAlive(sink)
			})

			b.Run(fmt.Sprintf("connections=%d/events=%d/per-conn-pb", connections, eventCount), func(b *testing.B) {
				sink := &fanoutSink{}
				b.ReportAllocs()
				b.ResetTimer()
				started := time.Now()
				for i := 0; i < b.N; i++ {
					for conn := 0; conn < connections; conn++ {
						frame, err := encodeServerFrame(protoEvents)
						if err != nil {
							b.Fatalf("encode per-connection frame: %v", err)
						}
						sink.write(frame)
					}
				}
				reportFanoutMetrics(b, connections, eventCount, time.Since(started), sink)
				runtime.KeepAlive(sink)
			})

			b.Run(fmt.Sprintf("connections=%d/events=%d/shared-pb", connections, eventCount), func(b *testing.B) {
				sink := &fanoutSink{}
				b.ReportAllocs()
				b.ResetTimer()
				started := time.Now()
				for i := 0; i < b.N; i++ {
					frame, err := encodeServerFrame(protoEvents)
					if err != nil {
						b.Fatalf("encode shared frame: %v", err)
					}
					for conn := 0; conn < connections; conn++ {
						sink.write(frame)
					}
				}
				reportFanoutMetrics(b, connections, eventCount, time.Since(started), sink)
				runtime.KeepAlive(sink)
			})
		}
	}
}

// BenchmarkFanoutSharedQueue exercises the production queue path: one shared
// frame is enqueued on N connection queues, then each queue is drained exactly
// as the writer would drain it. It captures the per-connection enqueue/dequeue
// overhead that the pure encode benchmark omits.
func BenchmarkFanoutSharedQueue(b *testing.B) {
	for _, connections := range []int{100, 500, 1000} {
		for _, eventCount := range []int{1, 16, 128} {
			events := benchmarkDeliveryEvents(eventCount)
			protoEvents := benchmarkServerEvents(events)
			b.Run(fmt.Sprintf("connections=%d/events=%d/shared-pb-queue", connections, eventCount), func(b *testing.B) {
				queues := make([]*outboundQueue, connections)
				scratch := make([][]outboundItem, connections)
				for i := range queues {
					queues[i] = newOutboundQueue()
				}
				sink := &fanoutSink{}
				b.ReportAllocs()
				b.ResetTimer()
				started := time.Now()
				for i := 0; i < b.N; i++ {
					frame, err := encodeServerFrame(protoEvents)
					if err != nil {
						b.Fatalf("encode shared frame: %v", err)
					}
					for _, queue := range queues {
						if err := queue.enqueueEncodedFrame(frame, eventCount, false); err != nil {
							b.Fatalf("enqueue shared frame: %v", err)
						}
					}
					for j, queue := range queues {
						batch := queue.takeInto(eventCount, scratch[j][:0])
						for _, item := range batch {
							if item.rawFrame != nil {
								sink.write(item.rawFrame)
								continue
							}
							encoded, err := encodeServerFrame(item.events)
							if err != nil {
								b.Fatalf("encode drained event item: %v", err)
							}
							sink.write(encoded)
						}
						scratch[j] = clearOutboundItems(batch)
					}
				}
				reportFanoutMetrics(b, connections, eventCount, time.Since(started), sink)
				runtime.KeepAlive(sink)
			})
		}
	}
}
