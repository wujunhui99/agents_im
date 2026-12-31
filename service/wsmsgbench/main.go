// Command wsmsgbench measures end-to-end message send throughput over WebSocket
// (binary ClientFrame send_message) for one gateway implementation.
package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"os"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
	"google.golang.org/protobuf/proto"

	wspb "github.com/wujunhui99/agents_im_protocol/ws/v1"
)

type loginResp struct {
	Data struct {
		Token  string `json:"token"`
		UserID string `json:"user_id"`
	} `json:"data"`
}
type groupResp struct {
	Data struct {
		GroupID string `json:"group_id"`
	} `json:"data"`
}

func post(url string, body any, token string) ([]byte, error) {
	b, _ := json.Marshal(body)
	req, _ := http.NewRequest(http.MethodPost, url, bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var buf bytes.Buffer
	_, _ = buf.ReadFrom(resp.Body)
	if resp.StatusCode >= 300 {
		return buf.Bytes(), fmt.Errorf("%s: %s", resp.Status, buf.String())
	}
	return buf.Bytes(), nil
}

func frame(cmd *wspb.ClientFrame) []byte {
	body, _ := proto.Marshal(cmd)
	out := make([]byte, 4+len(body))
	binary.BigEndian.PutUint32(out[:4], uint32(len(body)))
	copy(out[4:], body)
	return out
}

func main() {
	httpBase := flag.String("http", "http://127.0.0.1:8080", "HTTP base")
	wsURL := flag.String("ws", "ws://127.0.0.1:8084/ws", "WS endpoint")
	users := flag.Int("users", 20, "users/connections")
	msgs := flag.Int("messages", 50, "messages per user")
	adminPass := flag.String("admin-pass", os.Getenv("ADMIN_PW"), "admin password")
	pass := flag.String("pass", "Bench!2026#msg", "test user password")
	timeout := flag.Duration("timeout", 60*time.Second, "timeout")
	flag.Parse()

	raw, err := post(*httpBase+"/auth/login", map[string]any{"identifier": "amin", "password": *adminPass, "device": "wsmsgbench-admin"}, "")
	if err != nil {
		panic(err)
	}
	var adm loginResp
	_ = json.Unmarshal(raw, &adm)

	type user struct{ token, uid string }
	us := make([]user, 0, *users)
	for i := 0; i < *users; i++ {
		ident := fmt.Sprintf("wsmsg_%d", i)
		_, _ = post(*httpBase+"/admin/test-accounts", map[string]any{"identifier": ident, "displayName": ident, "password": *pass}, adm.Data.Token)
		raw, err := post(*httpBase+"/auth/login", map[string]any{"identifier": ident, "password": *pass, "device": "wsmsg"}, "")
		if err != nil {
			panic(err)
		}
		var lr loginResp
		_ = json.Unmarshal(raw, &lr)
		us = append(us, user{lr.Data.Token, lr.Data.UserID})
	}
	uids := make([]string, len(us))
	for i := range us {
		uids[i] = us[i].uid
	}
	// One conversation per user keeps messages parallel instead of serialising the
	// whole benchmark on a single conversation's seq lock.
	gids := make([]string, len(us))
	for i := range us {
		raw, err := post(*httpBase+"/groups", map[string]any{"name": fmt.Sprintf("wsmsgbench_%d", i), "member_user_ids": []string{uids[i]}}, adm.Data.Token)
		if err != nil {
			panic(err)
		}
		var gr groupResp
		_ = json.Unmarshal(raw, &gr)
		gids[i] = gr.Data.GroupID
	}

	var ok, failed atomic.Int64
	var latMu sync.Mutex
	var lat []float64
	pending := make(chan struct{}, 1)
	var acked atomic.Int64
	want := int64(*users * *msgs)
	done := make(chan struct{})

	conns := make([]*websocket.Conn, len(us))
	sentAt := make([]map[string]time.Time, len(us))
	var mu sync.Mutex
	for i := range us {
		d := websocket.Dialer{Subprotocols: []string{"agents-im.ws.v1"}}
		c, _, err := d.Dial(*wsURL+"?token="+us[i].token, http.Header{})
		if err != nil {
			panic(fmt.Sprintf("dial %d: %v", i, err))
		}
		conns[i] = c
		sentAt[i] = map[string]time.Time{}
		idx := i
		go func() {
			for {
				_, msg, err := c.ReadMessage()
				if err != nil {
					return
				}
				if len(msg) < 4 {
					continue
				}
				n := int(binary.BigEndian.Uint32(msg[:4]))
				if n <= 0 || 4+n > len(msg) {
					continue
				}
				var f wspb.ServerFrame
				if proto.Unmarshal(msg[4:4+n], &f) != nil {
					continue
				}
				for _, ev := range f.Events {
					ack := ev.GetCommandAck()
					if ack == nil {
						continue
					}
					mu.Lock()
					t0, has := sentAt[idx][ack.GetRequestId()]
					if has {
						delete(sentAt[idx], ack.GetRequestId())
					}
					mu.Unlock()
					if has {
						latMu.Lock()
						lat = append(lat, float64(time.Since(t0).Microseconds())/1000)
						latMu.Unlock()
					}
					if ack.GetStatus() == "ok" {
						ok.Add(1)
					} else {
						failed.Add(1)
					}
					if acked.Add(1) >= want {
						select {
						case done <- struct{}{}:
						default:
						}
					}
				}
			}
		}()
	}

	start := time.Now()
	for j := 0; j < *msgs; j++ {
		for i := range us {
			rid := fmt.Sprintf("u%d-m%d-%d", i, j, time.Now().UnixNano())
			mu.Lock()
			sentAt[i][rid] = time.Now()
			mu.Unlock()
			cf := &wspb.ClientFrame{RequestId: rid, Command: &wspb.ClientFrame_SendMessage{SendMessage: &wspb.SendMessageCommand{
				ChatType: "group", GroupId: gids[i], ClientMsgId: rid, ContentType: "text", Content: "x",
			}}}
			if err := conns[i].WriteMessage(websocket.BinaryMessage, frame(cf)); err != nil {
				failed.Add(1)
				acked.Add(1)
			}
		}
	}
	select {
	case <-done:
	case <-time.After(*timeout):
	}
	elapsed := time.Since(start)
	sort.Float64s(lat)
	var p50, p99 float64
	if len(lat) > 0 {
		p50 = lat[len(lat)*50/100]
		p99 = lat[len(lat)*99/100]
	}
	fmt.Printf("users=%d msgs/user=%d ok=%d failed=%d elapsed=%s msg/s=%.0f ack_p50=%.2fms ack_p99=%.2fms\n",
		*users, *msgs, ok.Load(), failed.Load(), elapsed.Round(time.Millisecond), float64(ok.Load())/elapsed.Seconds(), p50, p99)
	for _, c := range conns {
		c.Close()
	}
	_ = pending
}
