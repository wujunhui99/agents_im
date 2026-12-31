package grpcserver

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	topupmoney "github.com/wujunhui99/agents_im/service/payment/internal/topup/money"
	topuppayment "github.com/wujunhui99/agents_im/service/payment/internal/topup/payment"
	topupprovider "github.com/wujunhui99/agents_im/service/payment/internal/topup/provider"
	topupstore "github.com/wujunhui99/agents_im/service/payment/internal/topup/store"
	paymentv1 "github.com/wujunhui99/agents_im/service/payment/pb/paymentv1"
)

type fakeRepo struct {
	topups map[string]*topupstore.Topup
}

func (f *fakeRepo) InsertTopup(_ context.Context, t *topupstore.Topup) error {
	f.topups[t.ID] = t
	return nil
}
func (f *fakeRepo) GetTopup(_ context.Context, id string) (*topupstore.Topup, error) {
	t, ok := f.topups[id]
	if !ok {
		return nil, &topupstore.ErrNotFound{ID: id}
	}
	cp := *t
	return &cp, nil
}
func (f *fakeRepo) ClaimEvent(context.Context, string, string, string, string, time.Time) (topupstore.EventClaimState, error) {
	return topupstore.ClaimAcquired, nil
}
func (f *fakeRepo) MarkEventProcessed(context.Context, string) error { return nil }
func (f *fakeRepo) ReleaseEventClaim(context.Context, string) error  { return nil }
func (f *fakeRepo) FinishEvent(context.Context, string, *topupstore.FinalizeTopup) error {
	return nil
}
func (f *fakeRepo) ListPendingAlipayTopups(context.Context, int) ([]*topupstore.Topup, error) {
	return nil, nil
}
func (f *fakeRepo) Ping(context.Context) error { return nil }
func (f *fakeRepo) Close()                     {}

type fakeProvider struct{}

func (fakeProvider) Name() topupprovider.Name { return topupprovider.NameCreem }
func (fakeProvider) Currency() string         { return "USD" }
func (fakeProvider) CreateTopupCheckout(_ context.Context, in topupprovider.CheckoutInput) (topupprovider.CheckoutResult, error) {
	return topupprovider.CheckoutResult{CheckoutURL: "https://checkout.test/" + in.ID, ExpiresAt: "2026-12-19T12:00:00Z", SessionID: "sess_1"}, nil
}
func (fakeProvider) VerifyAndParseWebhook([]byte, http.Header) topupprovider.WebhookResult {
	return topupprovider.WebhookResult{Status: 401, Error: "invalid_signature"}
}

type fakeCredit struct{}

func (fakeCredit) Grant(context.Context, topuppayment.CreditGrant) error { return nil }

func newTestServer(t *testing.T) (*Server, *fakeRepo) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "provider"), []byte("creem"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "strategy"), []byte("single"), 0o600); err != nil {
		t.Fatal(err)
	}
	router := topupprovider.NewRouter(map[topupprovider.Name]topupprovider.Provider{topupprovider.NameCreem: fakeProvider{}}, dir, "", topupprovider.NameWaffo)
	rate, err := topupmoney.ParseRate("6.70")
	if err != nil {
		t.Fatal(err)
	}
	repo := &fakeRepo{topups: map[string]*topupstore.Topup{}}
	svc := topuppayment.NewService(topuppayment.Options{
		Repo: repo, Router: router, Credit: fakeCredit{},
		PointsPerUSD: 200, MaxTopupUSD: 500, USDToCNY: rate, CheckoutExpiresSeconds: 7200,
		SuccessURLUAT: "https://uat.agtim.xyz/me/credit", SuccessURLProd: "https://agtim.xyz/me/credit",
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	return New(svc, "test"), repo
}

func TestPaymentConfigAndTopupCheckoutOverGRPC(t *testing.T) {
	srv, repo := newTestServer(t)
	cfgResp, err := srv.GetPaymentConfig(context.Background(), &paymentv1.GetPaymentConfigRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if cfgResp.GetProvider() != "creem" || cfgResp.GetStrategy() != "single" || !cfgResp.GetProviderAvailable() ||
		cfgResp.GetUsdToCny() != "6.70" || cfgResp.GetPointsPerUsd() != "200" {
		t.Fatalf("payment config = %+v", cfgResp)
	}

	resp, err := srv.CreateCheckout(context.Background(), &paymentv1.CreateCheckoutRequest{
		BuyerIdentity: "hum_1", BuyerEmail: "b@example.test", AmountUsd: "1.00", Environment: "uat",
	})
	if err != nil {
		t.Fatal(err)
	}
	if resp.GetTopupId() == "" || resp.GetCheckoutUrl() == "" || resp.GetAmountUsd() != "1.00" ||
		resp.GetCreditAmount() != "200" || resp.GetProvider() != "creem" || resp.GetCurrency() != "USD" {
		t.Fatalf("checkout response = %+v", resp)
	}
	if len(repo.topups) != 1 {
		t.Fatalf("stored topups = %d", len(repo.topups))
	}

	topup, err := srv.GetTopup(context.Background(), &paymentv1.GetTopupRequest{Id: resp.GetTopupId()})
	if err != nil {
		t.Fatal(err)
	}
	if topup.GetId() != resp.GetTopupId() || topup.GetKind() != topupstore.KindTopup ||
		topup.GetCreditAmount() != "200" || topup.GetProvider() != "creem" || topup.GetStatus() != topupstore.StatusPending {
		t.Fatalf("topup = %+v", topup)
	}
}

func TestPaymentGRPCErrorMapping(t *testing.T) {
	srv, _ := newTestServer(t)
	if _, err := srv.CreateCheckout(context.Background(), &paymentv1.CreateCheckoutRequest{
		BuyerIdentity: "hum_1", AmountUsd: "1.234",
	}); status.Code(err) != codes.InvalidArgument {
		t.Fatalf("invalid amount code = %v err=%v", status.Code(err), err)
	}
	if _, err := srv.GetTopup(context.Background(), &paymentv1.GetTopupRequest{Id: "missing"}); status.Code(err) != codes.NotFound {
		t.Fatalf("missing topup code = %v err=%v", status.Code(err), err)
	}
}
