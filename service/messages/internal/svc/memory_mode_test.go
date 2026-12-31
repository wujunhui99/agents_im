package svc_test

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/wujunhui99/agents_im/pkg/publicid"
	"github.com/wujunhui99/agents_im/service/messages/internal/config"
	"github.com/wujunhui99/agents_im/service/messages/internal/logic"
	"github.com/wujunhui99/agents_im/service/messages/internal/memoryseed"
	"github.com/wujunhui99/agents_im/service/messages/internal/svc"
	"github.com/wujunhui99/agents_im_protocol/gateway/v1"
	"github.com/wujunhui99/agents_im_protocol/msg/v1"
	"github.com/zeromicro/go-zero/zrpc"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type fakeGateway struct {
	gateway.UnimplementedGatewayServiceServer
}

func (fakeGateway) BatchPushEvents(context.Context, *gateway.BatchPushEventsReq) (*gateway.BatchPushEventsResp, error) {
	return &gateway.BatchPushEventsResp{}, nil
}

// TestMemoryModeNoPostgres is the end-to-end memory-mode guard: the service is
// built with Storage.Backend=memory and a DataSource that cannot possibly answer
// a query (port 1). SendMessage, PullMessages and GetConversationsSeqState must
// still work because the public-id directory, the social ACL and the message
// store are all in process. Any accidental pgx query fails the test.
func TestMemoryModeNoPostgres(t *testing.T) {
	t.Setenv("MESSAGES_STORAGE_BACKEND", "")
	t.Setenv("MESSAGES_PUBLICMAP_BACKEND", "")
	t.Setenv("MESSAGES_MEMORY_SEED_FILE", "")
	t.Setenv("MESSAGES_PUBLICMAP_SEED_FILE", "")
	t.Setenv("MESSAGES_ASYNC_WRITE", "")
	t.Setenv("REDIS_ADDR", "")

	seedPath := writeMemorySeed(t)
	gatewayAddr := startFakeGateway(t)

	cfg := config.Config{
		DataSource: "postgres://nobody:nobody@127.0.0.1:1/none?sslmode=disable&connect_timeout=1",
		Storage:    config.StorageConfig{Backend: "memory"},
		PublicMap:  config.PublicMapConfig{Backend: "memory", SeedFile: seedPath},
		// The memory ACL makes the social endpoints irrelevant. Media is still a
		// required client (attachments only); point it at the fake listener so the
		// lazy zrpc dial succeeds without pulling in another service.
		GroupsRPC:   zrpc.RpcClientConf{Endpoints: []string{"127.0.0.1:1"}, Timeout: 1000},
		FriendsRPC:  zrpc.RpcClientConf{Endpoints: []string{"127.0.0.1:1"}, Timeout: 1000},
		ResourceRPC: zrpc.RpcClientConf{Endpoints: []string{gatewayAddr}, Timeout: 1000},
		Gateway:     config.GatewayConfig{Target: gatewayAddr, PushTimeoutSeconds: 1, RefreshSeconds: 60},
		Probe:       config.ProbeConfig{},
	}
	svcCtx := svc.NewServiceContext(cfg)
	t.Cleanup(svcCtx.Close)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	sender, receiver := "1001", "1002"
	publicSender, err := publicid.Derive(publicid.KindHum, sender)
	if err != nil {
		t.Fatalf("derive sender: %v", err)
	}
	publicReceiver, err := publicid.Derive(publicid.KindHum, receiver)
	if err != nil {
		t.Fatalf("derive receiver: %v", err)
	}

	send := logic.NewSendMessageLogic(ctx, svcCtx)
	resp, err := send.SendMessage(&msg.SendMessageRequest{
		SenderId:    sender,
		ReceiverId:  receiver,
		ChatType:    "single",
		ClientMsgId: "memory-mode-1",
		ContentType: "text",
		Content:     "hello without postgres",
	})
	if err != nil {
		t.Fatalf("SendMessage: %v", err)
	}
	if resp.GetMessage().GetSeq() != 1 {
		t.Fatalf("seq = %d, want 1", resp.GetMessage().GetSeq())
	}
	if got := resp.GetMessage().GetPublicSenderId(); got != publicSender {
		t.Fatalf("public sender = %q, want %q", got, publicSender)
	}
	if got := resp.GetMessage().GetPublicReceiverId(); got != publicReceiver {
		t.Fatalf("public receiver = %q, want %q", got, publicReceiver)
	}
	if !publicid.IsPublicID(resp.GetMessage().GetServerMsgId()) {
		t.Fatalf("server_msg_id = %q, want a msg_ public id", resp.GetMessage().GetServerMsgId())
	}

	// Pull by the receiver: the single-chat access rule is pure domain, so no
	// social call is involved.
	pull, err := logic.NewPullMessagesLogic(ctx, svcCtx).PullMessages(&msg.PullMessagesRequest{
		UserId:         receiver,
		ConversationId: "single:" + sender + ":" + receiver,
	})
	if err != nil {
		t.Fatalf("PullMessages: %v", err)
	}
	if len(pull.GetMessages()) != 1 || pull.GetMessages()[0].GetSeq() != 1 {
		t.Fatalf("pulled = %+v", pull.GetMessages())
	}

	// Seq state goes through the same enrichment and the same memory store.
	state, err := logic.NewGetConversationsSeqStateLogic(ctx, svcCtx).GetConversationsSeqState(&msg.GetConversationsSeqStateRequest{
		UserId:          receiver,
		ConversationIds: []string{"single:" + sender + ":" + receiver},
	})
	if err != nil {
		t.Fatalf("GetConversationsSeqState: %v", err)
	}
	if len(state.GetStates()) != 1 || state.GetStates()[0].GetMaxSeq() != 1 || state.GetStates()[0].GetUnreadCount() != 1 {
		t.Fatalf("state = %+v", state.GetStates())
	}
	if got := state.GetStates()[0].GetConversationId(); got != "single:"+publicSender+":"+publicReceiver {
		t.Fatalf("public conversation id = %q, want public components", got)
	}

	// A non-friend single chat must still be rejected by the memory ACL.
	_, err = send.SendMessage(&msg.SendMessageRequest{
		SenderId:    "1003",
		ReceiverId:  receiver,
		ChatType:    "single",
		ClientMsgId: "memory-mode-nonfriend",
		ContentType: "text",
		Content:     "denied",
	})
	if status.Code(err) != codes.PermissionDenied {
		t.Fatalf("non-friend send err = %v, want PermissionDenied", err)
	}

	// Group send/pull uses the seeded members (no groups-rpc call).
	groupResp, err := send.SendMessage(&msg.SendMessageRequest{
		SenderId:    sender,
		GroupId:     "5001",
		ChatType:    "group",
		ClientMsgId: "memory-mode-group-1",
		ContentType: "text",
		Content:     "hello group",
	})
	if err != nil {
		t.Fatalf("group SendMessage: %v", err)
	}
	if !publicid.IsPublicID(groupResp.GetMessage().GetPublicGroupId()) {
		t.Fatalf("public group id = %q", groupResp.GetMessage().GetPublicGroupId())
	}
	// The per-user state row is materialised by the pipeline's state lane after
	// the ACK; poll until the pull can see it.
	var groupPull *msg.PullMessagesResponse
	deadline := time.Now().Add(2 * time.Second)
	for {
		groupPull, err = logic.NewPullMessagesLogic(ctx, svcCtx).PullMessages(&msg.PullMessagesRequest{
			UserId:         receiver,
			ConversationId: "group:5001",
		})
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("group PullMessages: %v", err)
		}
		time.Sleep(5 * time.Millisecond)
	}
	if len(groupPull.GetMessages()) != 1 || groupPull.GetMessages()[0].GetSeq() != 1 {
		t.Fatalf("group pulled = %+v", groupPull.GetMessages())
	}
	if _, err := logic.NewPullMessagesLogic(ctx, svcCtx).PullMessages(&msg.PullMessagesRequest{
		UserId:         "1003",
		ConversationId: "group:5001",
	}); status.Code(err) != codes.PermissionDenied {
		t.Fatalf("non-member group pull err = %v, want PermissionDenied", err)
	}
}

func startFakeGateway(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen fake gateway: %v", err)
	}
	server := grpc.NewServer()
	gateway.RegisterGatewayServiceServer(server, fakeGateway{})
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)
	return listener.Addr().String()
}

func writeMemorySeed(t *testing.T) string {
	t.Helper()
	account := func(id string) string {
		publicID, err := publicid.Derive(publicid.KindHum, id)
		if err != nil {
			t.Fatalf("derive %s: %v", id, err)
		}
		return publicID
	}
	groupID, err := publicid.Derive(publicid.KindGrp, "5001")
	if err != nil {
		t.Fatalf("derive group: %v", err)
	}
	seed := memoryseed.Seed{
		Accounts: map[string]string{
			"1001": account("1001"),
			"1002": account("1002"),
			"1003": account("1003"),
		},
		Groups:       map[string]string{"5001": groupID},
		Friendships:  [][]string{{"1001", "1002"}},
		GroupMembers: map[string][]string{"5001": {"1001", "1002"}},
	}
	raw, err := json.Marshal(seed)
	if err != nil {
		t.Fatalf("marshal seed: %v", err)
	}
	path := filepath.Join(t.TempDir(), "memory-seed.json")
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatalf("write seed: %v", err)
	}
	return path
}
