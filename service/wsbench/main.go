// Command wsbench measures WebSocket fanout throughput/latency for one service.
// It creates N test users, opens N WS connections (binary subprotocol), then
// pushes M message_received events to all users and waits until every client
// received every event.
package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"os"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/protobuf/proto"

	gatewaypb "github.com/wujunhui99/agents_im_protocol/gateway/v1"
	wspb "github.com/wujunhui99/agents_im_protocol/ws/v1"

	"github.com/wujunhui99/agents_im/pkg/gateway/delivery"
)

type loginResp struct {
	Data struct {
		Token  string `json:"token"`
		UserID string `json:"user_id"`
	} `json:"data"`
}

func postJSON(url string, body any, token string) ([]byte, error) {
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
	buf := make([]byte, 0, 1024)
	tmp := make([]byte, 4096)
	for {
		n, err := resp.Body.Read(tmp)
		buf = append(buf, tmp[:n]...)
		if err != nil {
			break
		}
	}
	if resp.StatusCode >= 300 {
		return buf, fmt.Errorf("%s: %s", resp.Status, string(buf))
	}
	return buf, nil
}

type readerFunc func([]byte) int

func main() {
	httpBase := flag.String("http", "http://127.0.0.1:8080", "gateway HTTP base")
	wsURL := flag.String("ws", "ws://127.0.0.1:8084/ws", "websocket endpoint")
	grpcAddr := flag.String("grpc", "127.0.0.1:9101", "push gRPC address")
	users := flag.Int("users", 50, "number of users/connections")
	events := flag.Int("events", 200, "events per user")
	batch := flag.Int("batch", 16, "events per BatchPushEvents call")
	adminPass := flag.String("admin-pass", os.Getenv("ADMIN_PW"), "admin password")
	pass := flag.String("pass", "Bench!2026#pw", "test user password")
	timeout := flag.Duration("timeout", 20*time.Second, "delivery timeout")
	flag.Parse()

	adminPass2 := *adminPass
	raw, err := postJSON(*httpBase+"/auth/login", map[string]any{"email": "amin@test.local", "password": adminPass2, "device": "wsbench-admin"}, "")
	if err != nil {
		panic(err)
	}
	var adm loginResp
	_ = json.Unmarshal(raw, &adm)

	type user struct{ token, uid string }
	us := make([]user, 0, *users)
	for i := 0; i < *users; i++ {
		name := fmt.Sprintf("wsbench_%d", i)
		email := name + "@test.local"
		_, _ = postJSON(*httpBase+"/admin/test-accounts", map[string]any{"email": email, "displayName": name, "password": *pass}, adm.Data.Token)
		raw, err := postJSON(*httpBase+"/auth/login", map[string]any{"email": email, "password": *pass, "device": "wsbench"}, "")
		if err != nil {
			panic(err)
		}
		var lr loginResp
		_ = json.Unmarshal(raw, &lr)
		us = append(us, user{token: lr.Data.Token, uid: lr.Data.UserID})
	}

	var received atomic.Int64
	perClient := make([]atomic.Int64, len(us))
	conns := make([]*websocket.Conn, 0, len(us))
	for i, u := range us {
		d := websocket.Dialer{Subprotocols: []string{"agents-im.ws.v1"}}
		c, _, err := d.Dial(*wsURL+"?token="+u.token, http.Header{})
		if err != nil {
			panic(fmt.Sprintf("dial %d: %v", i, err))
		}
		conns = append(conns, c)
		idx := i
		go func() {
			for {
				_, msg, err := c.ReadMessage()
				if err != nil {
					return
				}
				// Server frames are u32 big-endian length + protobuf body.
				if len(msg) < 4 {
					continue
				}
				size := int(binary.BigEndian.Uint32(msg[:4]))
				if size <= 0 || 4+size > len(msg) {
					continue
				}
				var frame wspb.ServerFrame
				if err := proto.Unmarshal(msg[4:4+size], &frame); err != nil {
					continue
				}
				n := int64(len(frame.Events))
				received.Add(n)
				perClient[idx].Add(n)
			}
		}()
	}

	// Connect push client.
	conn, err := grpc.NewClient(*grpcAddr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		panic(err)
	}
	cli := gatewaypb.NewGatewayServiceClient(conn)

	uids := make([]string, len(us))
	for i := range us {
		uids[i] = us[i].uid
	}

	start := time.Now()
	total := int64(0)
	for e := 0; e < *events; e += *batch {
		evs := make([]*gatewaypb.PushEvent, 0, *batch)
		for j := 0; j < *batch && e+j < *events; j++ {
			mid := fmt.Sprintf("ev-%d", e+j)
			payload, _ := json.Marshal(delivery.NewMessageEvent(delivery.EventMessageReceived, delivery.Message{
				ServerMsgID:    mid,
				ClientMsgID:    mid,
				ConversationID: "bench:fanout",
				Seq:            int64(e + j + 1),
				SenderID:       "bench",
				ContentType:    "text",
				Content:        "x",
				SendTime:       time.Now().UnixMilli(),
			}))
			evs = append(evs, &gatewaypb.PushEvent{
				EventType:      delivery.EventMessageReceived,
				ConversationId: "bench:fanout",
				PushToUserIds:  uids,
				EventJson:      payload,
			})
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_, err := cli.BatchPushEvents(ctx, &gatewaypb.BatchPushEventsReq{Events: evs})
		cancel()
		if err != nil {
			panic(fmt.Sprintf("push: %v", err))
		}
		total += int64(len(evs))
	}

	want := total * int64(len(us))
	deadline := time.Now().Add(*timeout)
	for time.Now().Before(deadline) {
		if received.Load() >= want {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	elapsed := time.Since(start)
	missing := want - received.Load()
	fmt.Printf("users=%d events=%d want=%d received=%d missing=%d elapsed=%s rate=%.0f events/s\n",
		*users, total, want, received.Load(), missing, elapsed.Round(time.Millisecond), float64(received.Load())/elapsed.Seconds())
	for i := range conns {
		conns[i].Close()
	}
}
