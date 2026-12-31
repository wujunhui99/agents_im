package creditclient

import (
	"context"
	"net"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	creditv1 "github.com/wujunhui99/agents_im/service/credit/pb/creditv1"
	"github.com/wujunhui99/agents_im/service/payment/internal/topup/payment"
)

type fakeCreditServer struct {
	creditv1.UnimplementedCreditServer
	got      *creditv1.GrantRequest
	gotToken string
	response *creditv1.GrantResponse
	failWith error
}

func (f *fakeCreditServer) Grant(ctx context.Context, req *creditv1.GrantRequest) (*creditv1.GrantResponse, error) {
	f.got = req
	if md, ok := metadata.FromIncomingContext(ctx); ok {
		values := md.Get("x-internal-token")
		if len(values) > 0 {
			f.gotToken = values[0]
		}
	}
	if f.failWith != nil {
		return nil, f.failWith
	}
	return f.response, nil
}

func startFakeCredit(t *testing.T, fake *fakeCreditServer) (*grpc.ClientConn, func()) {
	t.Helper()
	listener := bufconn.Listen(1024 * 1024)
	server := grpc.NewServer()
	creditv1.RegisterCreditServer(server, fake)
	go func() { _ = server.Serve(listener) }()
	conn, err := grpc.NewClient("passthrough:///bufnet",
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return listener.DialContext(ctx) }),
		grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	return conn, func() {
		_ = conn.Close()
		server.Stop()
		_ = listener.Close()
	}
}

func TestCreditClientGrantSendsProtoFieldsAndInternalToken(t *testing.T) {
	fake := &fakeCreditServer{response: &creditv1.GrantResponse{GrantId: "grt_1", AccountId: "acc_1", Amount: "5.0000", Replayed: true}}
	conn, cleanup := startFakeCredit(t, fake)
	defer cleanup()
	client := New(conn, "internal-token")
	expires := time.Now().Add(24 * time.Hour).UTC().Format(time.RFC3339)
	if err := client.Grant(context.Background(), payment.CreditGrant{
		OwnerType: "user", OwnerID: "hum_1", Currency: "USD", Amount: "5.00", GrantKind: "expiring",
		ExpiresAt: expires, Reason: "waffo:pay_1", IdempotencyKey: "waffo:evt_1", OperatorID: "payment",
	}); err != nil {
		t.Fatal(err)
	}
	if fake.got == nil {
		t.Fatal("credit server did not receive a request")
	}
	req := fake.got
	if req.GetOwnerType() != "user" || req.GetOwnerId() != "hum_1" || req.GetCurrency() != "USD" ||
		req.GetAmount() != "5.00" || req.GetGrantKind() != "expiring" || req.GetExpiresAt() != expires ||
		req.GetReason() != "waffo:pay_1" || req.GetIdempotencyKey() != "waffo:evt_1" || req.GetOperatorId() != "payment" {
		t.Fatalf("grant request = %+v", req)
	}
	if fake.gotToken != "internal-token" {
		t.Fatalf("x-internal-token metadata = %q", fake.gotToken)
	}
}

func TestCreditClientGrantSurfacesErrorsAndRequiresGrantID(t *testing.T) {
	fake := &fakeCreditServer{failWith: status.Error(codes.Unavailable, "credit down")}
	conn, cleanup := startFakeCredit(t, fake)
	defer cleanup()
	client := New(conn, "token")
	in := payment.CreditGrant{OwnerType: "user", OwnerID: "hum_1", Currency: "USD", Amount: "5.00",
		GrantKind: "expiring", ExpiresAt: time.Now().Add(time.Hour).UTC().Format(time.RFC3339),
		IdempotencyKey: "creem:e"}
	if err := client.Grant(context.Background(), in); status.Code(err) != codes.Unavailable {
		t.Fatalf("credit error = %v", err)
	}
	if err := client.Grant(context.Background(), in); err == nil {
		t.Fatal("expected error")
	}
	fake.failWith = nil
	fake.response = &creditv1.GrantResponse{}
	if err := client.Grant(context.Background(), in); err == nil {
		t.Fatal("empty grant_id must be an error")
	}
}
