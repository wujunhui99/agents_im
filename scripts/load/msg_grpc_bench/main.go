// Command msg_grpc_bench is a minimal, dependency-free gRPC load generator for
// the messages memory-mode benchmark (issue #704). It also embeds a fake
// msg-gateway so the service can start without the rest of the cluster.
//
// Usage:
//
//	go run ./scripts/load/msg_grpc_bench gateway -addr 127.0.0.1:9102
//	go run ./scripts/load/msg_grpc_bench load -addr 127.0.0.1:9098 \
//	  -chat single -sender 1001 -receiver 1002 -concurrency 50 -total 2000
//
// It is intentionally not part of the production build surface: it only imports
// the generated protocol packages and grpc-go.
package main

import (
	"context"
	"flag"
	"fmt"
	"math"
	"net"
	"os"
	"os/signal"
	"sort"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	gatewaypb "github.com/wujunhui99/agents_im_protocol/gateway/v1"
	msgpb "github.com/wujunhui99/agents_im_protocol/msg/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
)

func main() {
	if len(os.Args) < 2 {
		usage()
	}
	switch os.Args[1] {
	case "gateway":
		runGateway(os.Args[2:])
	case "load":
		runLoad(os.Args[2:])
	default:
		usage()
	}
}

func usage() {
	fmt.Fprintf(os.Stderr, "usage: %s gateway|load [flags]\n", os.Args[0])
	os.Exit(2)
}

type fakeGateway struct {
	gatewaypb.UnimplementedGatewayServiceServer
}

func (fakeGateway) BatchPushEvents(_ context.Context, req *gatewaypb.BatchPushEventsReq) (*gatewaypb.BatchPushEventsResp, error) {
	resp := &gatewaypb.BatchPushEventsResp{Results: make([]*gatewaypb.PushEventResult, 0, len(req.GetEvents()))}
	for index, event := range req.GetEvents() {
		recipients := make([]*gatewaypb.RecipientDeliveryResult, 0, len(event.GetPushToUserIds()))
		for _, userID := range event.GetPushToUserIds() {
			recipients = append(recipients, &gatewaypb.RecipientDeliveryResult{UserId: userID, Status: "delivered"})
		}
		resp.Results = append(resp.Results, &gatewaypb.PushEventResult{Index: int32(index), Recipients: recipients})
	}
	return resp, nil
}

func runGateway(args []string) {
	fs := flag.NewFlagSet("gateway", flag.ExitOnError)
	addr := fs.String("addr", "127.0.0.1:9102", "listen address")
	_ = fs.Parse(args)

	listener, err := net.Listen("tcp", *addr)
	if err != nil {
		fmt.Fprintf(os.Stderr, "listen %s: %v\n", *addr, err)
		os.Exit(1)
	}
	server := grpc.NewServer()
	gatewaypb.RegisterGatewayServiceServer(server, fakeGateway{})
	go func() {
		signals := make(chan os.Signal, 1)
		signal.Notify(signals, syscall.SIGINT, syscall.SIGTERM)
		<-signals
		server.GracefulStop()
	}()
	fmt.Printf("fake msg-gateway listening on %s\n", listener.Addr())
	if err := server.Serve(listener); err != nil {
		fmt.Fprintf(os.Stderr, "serve: %v\n", err)
		os.Exit(1)
	}
}

func runLoad(args []string) {
	fs := flag.NewFlagSet("load", flag.ExitOnError)
	addr := fs.String("addr", "127.0.0.1:9098", "messages gRPC address")
	chat := fs.String("chat", "single", "single|group")
	sender := fs.String("sender", "1001", "sender internal id")
	receiver := fs.String("receiver", "1002", "receiver internal id (single chat)")
	groupID := fs.String("group", "5001", "group internal id (group chat)")
	concurrency := fs.Int("concurrency", 50, "concurrent senders")
	total := fs.Int("total", 2000, "total messages to send")
	warmup := fs.Int("warmup", 20, "warmup messages (not measured)")
	pull := fs.Int("pull", 0, "measured PullMessages calls after the send")
	state := fs.Int("state", 0, "measured GetConversationsSeqState calls after the send")
	limit := fs.Int64("limit", 50, "pull page size")
	timeout := fs.Duration("timeout", 10*time.Second, "per-RPC timeout")
	label := fs.String("label", "run", "label printed in the summary")
	verify := fs.Bool("verify", false, "print the final seq state of the conversation")
	_ = fs.Parse(args)

	if *chat != "single" && *chat != "group" {
		fmt.Fprintln(os.Stderr, "-chat must be single or group")
		os.Exit(2)
	}
	conversationID := "single:" + *sender + ":" + *receiver
	if *chat == "group" {
		conversationID = "group:" + *groupID
	}

	conn, err := grpc.NewClient(*addr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		fmt.Fprintf(os.Stderr, "dial %s: %v\n", *addr, err)
		os.Exit(1)
	}
	defer conn.Close()
	client := msgpb.NewMsgClient(conn)

	send := func(index int) error {
		ctx, cancel := context.WithTimeout(context.Background(), *timeout)
		defer cancel()
		req := &msgpb.SendMessageRequest{
			SenderId:    *sender,
			ChatType:    *chat,
			ClientMsgId: fmt.Sprintf("%s-%d-%d", *label, time.Now().UnixNano(), index),
			ContentType: "text",
			Content:     fmt.Sprintf(`{"text":"bench %d"}`, index),
		}
		if *chat == "single" {
			req.ReceiverId = *receiver
		} else {
			req.GroupId = *groupID
		}
		_, err := client.SendMessage(ctx, req)
		return err
	}

	// Warmup serially so the first connection/caches are not part of the number.
	for i := 0; i < *warmup; i++ {
		if err := send(-1 - i); err != nil {
			fmt.Fprintf(os.Stderr, "warmup %d: %v\n", i, err)
			os.Exit(1)
		}
	}

	latencies, failures, elapsed := runConcurrent(*concurrency, *total, send)
	reportRPC(*label+"-send", *concurrency, *total, latencies, failures, elapsed)

	if *pull > 0 {
		latencies, failures, elapsed = runConcurrent(*concurrency, *pull, func(index int) error {
			ctx, cancel := context.WithTimeout(context.Background(), *timeout)
			defer cancel()
			_, err := client.PullMessages(ctx, &msgpb.PullMessagesRequest{
				UserId:         *receiver,
				ConversationId: conversationID,
				Limit:          int32(*limit),
				Order:          "desc",
			})
			return err
		})
		reportRPC(*label+"-pull", *concurrency, *pull, latencies, failures, elapsed)
	}
	if *state > 0 {
		latencies, failures, elapsed = runConcurrent(*concurrency, *state, func(int) error {
			ctx, cancel := context.WithTimeout(context.Background(), *timeout)
			defer cancel()
			_, err := client.GetConversationsSeqState(ctx, &msgpb.GetConversationsSeqStateRequest{
				UserId:          *receiver,
				ConversationIds: []string{conversationID},
			})
			return err
		})
		reportRPC(*label+"-state", *concurrency, *state, latencies, failures, elapsed)
	}
	if *verify {
		ctx, cancel := context.WithTimeout(context.Background(), *timeout)
		defer cancel()
		state, err := client.GetConversationsSeqState(ctx, &msgpb.GetConversationsSeqStateRequest{
			UserId:          *receiver,
			ConversationIds: []string{conversationID},
		})
		if err != nil {
			fmt.Fprintf(os.Stderr, "verify state: %v\n", err)
			os.Exit(1)
		}
		for _, item := range state.GetStates() {
			fmt.Printf("verify conversation=%s max_seq=%d unread=%d has_read=%d\n",
				item.GetConversationId(), item.GetMaxSeq(), item.GetUnreadCount(), item.GetHasReadSeq())
		}
	}
	if len(failures) > 0 {
		os.Exit(1)
	}
}

func runConcurrent(concurrency, total int, fn func(int) error) ([]time.Duration, map[string]int, time.Duration) {
	var mu sync.Mutex
	latencies := make([]time.Duration, 0, total)
	failures := map[string]int{}
	var next int64

	workers := concurrency
	if workers > total {
		workers = total
	}
	var wg sync.WaitGroup
	wg.Add(workers)
	start := time.Now()
	for worker := 0; worker < workers; worker++ {
		go func() {
			defer wg.Done()
			for {
				index := int(atomic.AddInt64(&next, 1)) - 1
				if index >= total {
					return
				}
				begin := time.Now()
				err := fn(index)
				elapsed := time.Since(begin)
				mu.Lock()
				if err != nil {
					failures[status.Code(err).String()]++
				} else {
					latencies = append(latencies, elapsed)
				}
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	return latencies, failures, time.Since(start)
}

func reportRPC(label string, concurrency, total int, latencies []time.Duration, failures map[string]int, elapsed time.Duration) {
	sort.Slice(latencies, func(i, j int) bool { return latencies[i] < latencies[j] })
	ok := len(latencies)
	rps := 0.0
	if elapsed > 0 {
		rps = float64(ok) / elapsed.Seconds()
	}
	fmt.Printf("%s total=%d concurrency=%d ok=%d err=%d elapsed=%s rps=%.1f p50=%s p95=%s p99=%s max=%s\n",
		label, total, concurrency, ok, total-ok, elapsed.Round(time.Millisecond), rps,
		percentile(latencies, 0.50), percentile(latencies, 0.95), percentile(latencies, 0.99), maxLatency(latencies))
	for code, count := range failures {
		fmt.Printf("%s errors[%s]=%d\n", label, code, count)
	}
}

func percentile(sorted []time.Duration, p float64) time.Duration {
	if len(sorted) == 0 {
		return 0
	}
	index := int(math.Ceil(p*float64(len(sorted)))) - 1
	if index < 0 {
		index = 0
	}
	if index >= len(sorted) {
		index = len(sorted) - 1
	}
	return sorted[index]
}

func maxLatency(sorted []time.Duration) time.Duration {
	if len(sorted) == 0 {
		return 0
	}
	return sorted[len(sorted)-1]
}
