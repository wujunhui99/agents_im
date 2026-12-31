// Command msgsendbench drives messages's SendMessage over a direct gRPC
// connection and reports throughput and latency percentiles. It is the load
// generator used to compare the Postgres and Redis seq allocators
// (docs/qa/msg-seq-allocator-redis.md).
//
// It does not authenticate: messages's gRPC port is an internal (cluster) API.
// The bench users/groups must already exist; single chat also requires a
// friendship (the write path checks it) unless the service runs with
// MESSAGES_ALLOW_NON_FRIEND_SINGLE=true.
//
// Examples:
//
//	# single chat, 50 concurrent senders, 15s
//	go run ./tools/msgsendbench -addr 127.0.0.1:9098 -chat single \
//	  -sender usr_alice -receiver usr_bob -concurrency 50 -duration 15s
//
//	# group chat
//	go run ./tools/msgsendbench -addr 127.0.0.1:9098 -chat group \
//	  -sender usr_alice -group grp_bench -concurrency 200 -duration 15s
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net"
	"os"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	gatewayv1 "github.com/wujunhui99/agents_im_protocol/gateway/v1"
	msgv1 "github.com/wujunhui99/agents_im_protocol/msg/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
)

type sampleStats struct {
	Count int     `json:"count"`
	RPS   float64 `json:"rps"`
	P50Ms float64 `json:"p50_ms"`
	P95Ms float64 `json:"p95_ms"`
	P99Ms float64 `json:"p99_ms"`
	MaxMs float64 `json:"max_ms"`
	Mean  float64 `json:"mean_ms"`
}

type report struct {
	Addr        string      `json:"addr"`
	ChatType    string      `json:"chat_type"`
	Concurrency int         `json:"concurrency"`
	DurationMs  int64       `json:"duration_ms"`
	Requests    int64       `json:"requests"`
	Errors      int64       `json:"errors"`
	ErrorSample []string    `json:"error_samples,omitempty"`
	Window      sampleStats `json:"window"`
	WindowEnd   string      `json:"window_end"`
}

func main() {
	var (
		addr        = flag.String("addr", "127.0.0.1:9098", "messages gRPC address")
		chatType    = flag.String("chat", "single", "single|group")
		sender      = flag.String("sender", "usr_bench_a", "sender account id")
		receiver    = flag.String("receiver", "usr_bench_b", "single-chat receiver account id")
		groupID     = flag.String("group", "", "group id (chat=group)")
		concurrency = flag.Int("concurrency", 50, "concurrent sender goroutines")
		duration    = flag.Duration("duration", 10*time.Second, "measured window")
		warmup      = flag.Duration("warmup", 2*time.Second, "unmeasured warmup before the window")
		prefix      = flag.String("client-prefix", "", "client_msg_id prefix (default: bench-<unixnano>)")
		content     = flag.String("content", `{"text":"bench"}`, "message content")
		contentType = flag.String("content-type", "text", "message content type")
		timeout     = flag.Duration("timeout", 10*time.Second, "per-request timeout")
		jsonOut     = flag.Bool("json", false, "print one JSON line instead of the human summary")
		gatewayStub = flag.String("gateway-stub", "", "optional listen address for a stub gateway.v1 BatchPushEvents server (local benchmarks keep the async delivery lane from backing up)")
	)
	flag.Parse()

	if *chatType != "single" && *chatType != "group" {
		fatalf("-chat must be single or group")
	}
	if *chatType == "group" && *groupID == "" {
		fatalf("-chat group requires -group")
	}
	if *concurrency < 1 {
		fatalf("-concurrency must be positive")
	}
	if *prefix == "" {
		*prefix = fmt.Sprintf("bench-%d", time.Now().UnixNano())
	}

	if *gatewayStub != "" {
		stopStub, err := startGatewayStub(*gatewayStub)
		if err != nil {
			fatalf("start gateway stub on %s: %v", *gatewayStub, err)
		}
		defer stopStub()
		fmt.Fprintf(os.Stderr, "gateway stub listening on %s (BatchPushEvents -> OK)\n", *gatewayStub)
	}

	conn, err := grpc.NewClient(*addr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		fatalf("dial %s: %v", *addr, err)
	}
	defer conn.Close()
	client := msgv1.NewMsgClient(conn)

	runID := time.Now().UnixNano()
	var (
		requestID atomic.Int64
		okCount   atomic.Int64
		errCount  atomic.Int64
		errMu     sync.Mutex
		errSample []string
	)
	send := func(ctx context.Context) error {
		id := requestID.Add(1)
		req := &msgv1.SendMessageRequest{
			SenderId:    *sender,
			ClientMsgId: fmt.Sprintf("%s-%d-%d", *prefix, runID, id),
			ChatType:    *chatType,
			ContentType: *contentType,
			Content:     *content,
		}
		if *chatType == "group" {
			req.GroupId = *groupID
		} else {
			req.ReceiverId = *receiver
		}
		callCtx, cancel := context.WithTimeout(ctx, *timeout)
		defer cancel()
		_, err := client.SendMessage(callCtx, req)
		return err
	}

	start := time.Now()
	stopWarmup := start.Add(*warmup)
	stop := stopWarmup.Add(*duration)

	var (
		wg        sync.WaitGroup
		latMu     sync.Mutex
		latencies = make([]time.Duration, 0, *concurrency*1024)
	)
	for i := 0; i < *concurrency; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				if !time.Now().Before(stop) {
					return
				}
				callStart := time.Now()
				err := send(context.Background())
				elapsed := time.Since(callStart)
				if err != nil {
					errCount.Add(1)
					errMu.Lock()
					if len(errSample) < 5 {
						errSample = append(errSample, err.Error())
					}
					errMu.Unlock()
					continue
				}
				okCount.Add(1)
				// Only requests that started inside the measured window count.
				if callStart.After(stopWarmup) {
					latMu.Lock()
					latencies = append(latencies, elapsed)
					latMu.Unlock()
				}
			}
		}()
	}
	wg.Wait()

	measured := time.Since(stopWarmup)
	if measured <= 0 || measured > *duration+time.Second {
		measured = *duration
	}
	stats := computeStats(latencies, measured)
	out := report{
		Addr:        *addr,
		ChatType:    *chatType,
		Concurrency: *concurrency,
		DurationMs:  measured.Milliseconds(),
		Requests:    okCount.Load(),
		Errors:      errCount.Load(),
		ErrorSample: errSample,
		Window:      stats,
		WindowEnd:   time.Now().UTC().Format(time.RFC3339),
	}
	if *jsonOut {
		encoded, _ := json.Marshal(out)
		fmt.Println(string(encoded))
		return
	}
	fmt.Printf("addr=%s chat=%s concurrency=%d duration=%s\n", out.Addr, out.ChatType, out.Concurrency, measured.Round(time.Millisecond))
	fmt.Printf("requests=%d errors=%d rps=%.1f\n", out.Requests, out.Errors, stats.RPS)
	fmt.Printf("latency p50=%.2fms p95=%.2fms p99=%.2fms max=%.2fms mean=%.2fms (n=%d)\n",
		stats.P50Ms, stats.P95Ms, stats.P99Ms, stats.MaxMs, stats.Mean, stats.Count)
	for _, sample := range errSample {
		fmt.Printf("error sample: %s\n", sample)
	}
}

func computeStats(latencies []time.Duration, window time.Duration) sampleStats {
	stats := sampleStats{Count: len(latencies)}
	if len(latencies) == 0 {
		return stats
	}
	sorted := append([]time.Duration(nil), latencies...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
	ms := func(d time.Duration) float64 { return float64(d) / float64(time.Millisecond) }
	stats.P50Ms = ms(percentile(sorted, 50))
	stats.P95Ms = ms(percentile(sorted, 95))
	stats.P99Ms = ms(percentile(sorted, 99))
	stats.MaxMs = ms(sorted[len(sorted)-1])
	var total time.Duration
	for _, d := range sorted {
		total += d
	}
	stats.Mean = ms(total / time.Duration(len(sorted)))
	if window > 0 {
		stats.RPS = float64(len(sorted)) / window.Seconds()
	}
	return stats
}

// percentile returns the nearest-rank percentile of a sorted slice.
func percentile(sorted []time.Duration, p int) time.Duration {
	if len(sorted) == 0 {
		return 0
	}
	rank := (p*len(sorted) + 99) / 100
	if rank < 1 {
		rank = 1
	}
	if rank > len(sorted) {
		rank = len(sorted)
	}
	return sorted[rank-1]
}

// stubGateway accepts every BatchPushEvents batch immediately. It exists so a
// local benchmark measures the write path instead of the async delivery lane:
// without a gateway the pipeline queues and eventually drops push events, which
// would add back-pressure/latency that a real deployment does not have at the
// same concurrency.
type stubGateway struct {
	gatewayv1.UnimplementedGatewayServiceServer
}

func (stubGateway) BatchPushEvents(context.Context, *gatewayv1.BatchPushEventsReq) (*gatewayv1.BatchPushEventsResp, error) {
	return &gatewayv1.BatchPushEventsResp{}, nil
}

func startGatewayStub(addr string) (func(), error) {
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, err
	}
	server := grpc.NewServer()
	gatewayv1.RegisterGatewayServiceServer(server, stubGateway{})
	go func() { _ = server.Serve(listener) }()
	return server.Stop, nil
}

func fatalf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, format+"\n", args...)
	os.Exit(2)
}
