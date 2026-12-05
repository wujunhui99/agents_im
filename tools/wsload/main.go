// Command wsload opens N authenticated WebSocket connections against the
// agents_im gateway and measures connection success, heartbeat RTT and inbound
// frames. It is meant to run from a developer machine so the server under test
// does not compete with the load generator.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"os"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
)

type tokenFile struct {
	Tokens []string `json:"tokens"`
}

type stats struct {
	connected    int64
	dialFailed   int64
	frames       int64
	messages     int64
	heartbeats   int64
	heartbeatEr  int64
	readErrors   int64
	sendRequests int64
	sendOK       int64
	sendErrors   int64
	dialStatus   sync.Map
}

func main() {
	wsURL := flag.String("ws", "wss://agtim.xyz/ws", "WebSocket URL")
	tokensPath := flag.String("tokens", "", "file with one token per line, or JSON {\"tokens\":[...]}")
	connections := flag.Int("connections", 100, "number of connections (must have at least this many tokens)")
	duration := flag.Duration("duration", 30*time.Second, "test duration after all dials")
	heartbeat := flag.Duration("heartbeat", 5*time.Second, "heartbeat interval; 0 disables")
	devicePrefix := flag.String("device-prefix", "wsload", "X-Device-ID prefix")
	ramp := flag.Duration("ramp", 50*time.Millisecond, "delay between dials (0 = all at once)")
	group := flag.String("group", "", "group public id for send_message; empty disables sends")
	sendEvery := flag.Duration("send-every", 0, "per-sender send interval; 0 disables")
	senders := flag.Int("senders", 0, "first N connections send messages; 0 disables")
	jsonOut := flag.Bool("json", false, "print JSON summary")
	flag.Parse()

	raw, err := os.ReadFile(*tokensPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "read tokens: %v\n", err)
		os.Exit(2)
	}
	tokens := parseTokens(raw)
	if len(tokens) < *connections {
		fmt.Fprintf(os.Stderr, "need %d tokens, got %d\n", *connections, len(tokens))
		os.Exit(2)
	}

	var st stats
	var mu sync.Mutex
	rtts := make([]time.Duration, 0, 4096)
	start := time.Now()
	var wg sync.WaitGroup
	for i := 0; i < *connections; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if *ramp > 0 {
				time.Sleep(time.Duration(i) * *ramp)
			}
			runConn(*wsURL, tokens[i], fmt.Sprintf("%s-%04d", *devicePrefix, i), *heartbeat, *sendEvery, i < *senders, *group, *duration, &st, &mu, &rtts)
		}(i)
	}
	wg.Wait()
	elapsed := time.Since(start)

	sort.Slice(rtts, func(i, j int) bool { return rtts[i] < rtts[j] })
	p := func(q float64) time.Duration {
		if len(rtts) == 0 {
			return 0
		}
		return rtts[int(float64(len(rtts)-1)*q)]
	}
	statuses := map[int]int64{}
	st.dialStatus.Range(func(k, v any) bool { statuses[k.(int)] = atomic.LoadInt64(v.(*int64)); return true })
	summary := map[string]any{
		"dial_status": statuses,
		"ws":          *wsURL, "connections": *connections, "duration_seconds": elapsed.Seconds(),
		"connected": atomic.LoadInt64(&st.connected), "dial_failed": atomic.LoadInt64(&st.dialFailed),
		"frames": atomic.LoadInt64(&st.frames), "messages": atomic.LoadInt64(&st.messages),
		"heartbeats": atomic.LoadInt64(&st.heartbeats), "heartbeat_errors": atomic.LoadInt64(&st.heartbeatEr),
		"read_errors":   atomic.LoadInt64(&st.readErrors),
		"send_requests": atomic.LoadInt64(&st.sendRequests), "send_ok": atomic.LoadInt64(&st.sendOK), "send_errors": atomic.LoadInt64(&st.sendErrors),
		"rtt_ms": map[string]float64{"p50": ms(p(0.5)), "p95": ms(p(0.95)), "p99": ms(p(0.99))},
	}
	if *jsonOut {
		_ = json.NewEncoder(os.Stdout).Encode(summary)
		return
	}
	fmt.Printf("ws=%s connections=%d duration=%.1fs\n", *wsURL, *connections, elapsed.Seconds())
	fmt.Printf("dial_status=%v\n", statuses)
	fmt.Printf("connected=%d dial_failed=%d frames=%d messages=%d heartbeats=%d heartbeat_errors=%d read_errors=%d\n",
		summary["connected"], summary["dial_failed"], summary["frames"], summary["messages"],
		summary["heartbeats"], summary["heartbeat_errors"], summary["read_errors"])
	fmt.Printf("send_requests=%d send_ok=%d send_errors=%d\n", summary["send_requests"], summary["send_ok"], summary["send_errors"])
	fmt.Printf("heartbeat rtt p50=%.1fms p95=%.1fms p99=%.1fms\n", ms(p(0.5)), ms(p(0.95)), ms(p(0.99)))
}

func parseTokens(raw []byte) []string {
	var tf tokenFile
	if json.Unmarshal(raw, &tf) == nil && len(tf.Tokens) > 0 {
		return tf.Tokens
	}
	lines := strings.Split(string(raw), "\n")
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		if s := strings.TrimSpace(line); s != "" && !strings.HasPrefix(s, "#") {
			out = append(out, s)
		}
	}
	return out
}

func runConn(wsURL, token, device string, heartbeat, sendEvery time.Duration, sender bool, group string, duration time.Duration, st *stats, mu *sync.Mutex, rtts *[]time.Duration) {
	header := http.Header{}
	header.Set("Authorization", "Bearer "+token)
	header.Set("X-Device-ID", device)
	d := websocket.Dialer{HandshakeTimeout: 10 * time.Second}
	conn, resp, err := d.Dial(wsURL, header)
	if err != nil {
		atomic.AddInt64(&st.dialFailed, 1)
		if resp != nil {
			prev, _ := st.dialStatus.LoadOrStore(resp.StatusCode, new(int64))
			atomic.AddInt64(prev.(*int64), 1)
			_ = resp.Body.Close()
		}
		return
	}
	defer conn.Close()
	atomic.AddInt64(&st.connected, 1)
	_ = conn.SetReadDeadline(time.Now().Add(90 * time.Second))

	done := make(chan struct{})
	pending := &sync.Map{}
	go func() {
		defer close(done)
		for {
			_, raw, err := conn.ReadMessage()
			if err != nil {
				atomic.AddInt64(&st.readErrors, 1)
				return
			}
			atomic.AddInt64(&st.frames, 1)
			var env struct {
				Type      string          `json:"type"`
				RequestID string          `json:"request_id"`
				Data      json.RawMessage `json:"data"`
				Payload   json.RawMessage `json:"payload"`
			}
			if json.Unmarshal(raw, &env) != nil {
				continue
			}
			switch env.Type {
			case "heartbeat":
				atomic.AddInt64(&st.heartbeats, 1)
				if sent, ok := pending.LoadAndDelete(env.RequestID); ok {
					if d := time.Since(sent.(time.Time)); d > 0 && d < 10*time.Second {
						mu.Lock()
						*rtts = append(*rtts, d)
						mu.Unlock()
					}
				}
			case "message_received", "message_delivered":
				atomic.AddInt64(&st.messages, 1)
			case "send_message":
				if strings.Contains(string(env.Data), `"code"`) && strings.Contains(string(env.Data), `"status"`) {
					// best-effort; status is checked below via envelope
				}
				if strings.Contains(string(raw), `"status":"ok"`) || strings.Contains(string(raw), `"status": "ok"`) {
					atomic.AddInt64(&st.sendOK, 1)
				} else if strings.Contains(string(raw), `"error"`) {
					atomic.AddInt64(&st.sendErrors, 1)
				}
			}
		}
	}()

	var hbC <-chan time.Time
	var sendC <-chan time.Time
	if heartbeat > 0 {
		t := time.NewTicker(heartbeat)
		defer t.Stop()
		hbC = t.C
	}
	if sender && sendEvery > 0 && group != "" {
		t := time.NewTicker(sendEvery)
		defer t.Stop()
		sendC = t.C
	}
	deadline := time.After(duration)
	for {
		select {
		case <-done:
			return
		case <-deadline:
			return
		case <-hbC:
			reqID := fmt.Sprintf("%s-hb-%d", device, time.Now().UnixNano())
			pending.Store(reqID, time.Now())
			body := fmt.Sprintf(`{"request_id":%q,"type":"heartbeat","data":{}}`, reqID)
			_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
			if err := conn.WriteMessage(websocket.TextMessage, []byte(body)); err != nil {
				atomic.AddInt64(&st.heartbeatEr, 1)
				return
			}
		case <-sendC:
			reqID := fmt.Sprintf("%s-msg-%d", device, time.Now().UnixNano())
			body := fmt.Sprintf(`{"request_id":%q,"type":"send_message","data":{"chatType":"group","groupId":%q,"clientMsgId":%q,"contentType":"text","content":"wsload"}}`, reqID, group, reqID)
			atomic.AddInt64(&st.sendRequests, 1)
			_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
			if err := conn.WriteMessage(websocket.TextMessage, []byte(body)); err != nil {
				atomic.AddInt64(&st.sendErrors, 1)
				return
			}
		}
	}
	<-done
}

func ms(d time.Duration) float64 { return float64(d.Microseconds()) / 1000.0 }
