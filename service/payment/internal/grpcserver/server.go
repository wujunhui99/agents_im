// Package grpcserver exposes the internal payment.v1 gRPC API. The browser
// never talks gRPC: it uses the HTTP edge only (as in the existing BFF).
package grpcserver

import (
	"context"
	"strconv"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/wujunhui99/agents_im/service/payment/internal/payment"
	"github.com/wujunhui99/agents_im/service/payment/internal/store"
	paymentv1 "github.com/wujunhui99/agents_im/service/payment/pb/paymentv1"
)

// Server implements payment.v1.Payment.
type Server struct {
	paymentv1.UnimplementedPaymentServer
	svc *payment.Service
	env string
}

func New(svc *payment.Service, webhookEnv string) *Server {
	return &Server{svc: svc, env: webhookEnv}
}

func mapError(err *payment.Error) error {
	if err == nil {
		return nil
	}
	message := err.Message
	if message == "" {
		message = err.Code
	}
	switch err.Status {
	case 400:
		return status.Error(codes.InvalidArgument, message)
	case 404:
		return status.Error(codes.NotFound, message)
	case 503:
		return status.Error(codes.Unavailable, message)
	default:
		return status.Error(codes.Internal, message)
	}
}

func (s *Server) CreateCheckout(ctx context.Context, req *paymentv1.CreateCheckoutRequest) (*paymentv1.CreateCheckoutResponse, error) {
	resp, svcErr := s.svc.CreateCheckout(ctx, payment.CheckoutRequest{
		BuyerIdentity: req.GetBuyerIdentity(), BuyerEmail: req.GetBuyerEmail(),
		Environment: req.GetEnvironment(), Origin: req.GetOrigin(),
		AmountUSD: req.GetAmountUsd(), CreditAmount: req.GetCreditAmount(),
	})
	if svcErr != nil {
		return nil, mapError(svcErr)
	}
	return checkoutProto(resp), nil
}

func (s *Server) CreateSubscription(ctx context.Context, req *paymentv1.CreateSubscriptionRequest) (*paymentv1.CreateCheckoutResponse, error) {
	resp, svcErr := s.svc.CreateSubscription(ctx, payment.CheckoutRequest{
		BuyerIdentity: req.GetBuyerIdentity(), BuyerEmail: req.GetBuyerEmail(),
		Plan: req.GetPlan(), Environment: req.GetEnvironment(), Origin: req.GetOrigin(),
	})
	if svcErr != nil {
		return nil, mapError(svcErr)
	}
	return checkoutProto(resp), nil
}

func checkoutProto(resp *payment.CheckoutResponse) *paymentv1.CreateCheckoutResponse {
	return &paymentv1.CreateCheckoutResponse{
		TopupId: resp.TopupID, CheckoutUrl: resp.CheckoutURL, ExpiresAt: resp.ExpiresAt,
		AmountUsd: resp.AmountUSD, AmountCny: resp.AmountCNY, CreditAmount: resp.CreditAmount,
		Currency: resp.Currency, Provider: resp.Provider,
	}
}

func (s *Server) GetTopup(ctx context.Context, req *paymentv1.GetTopupRequest) (*paymentv1.Topup, error) {
	topup, svcErr := s.svc.GetTopup(ctx, req.GetId())
	if svcErr != nil {
		return nil, mapError(svcErr)
	}
	return topupProto(topup), nil
}

func topupProto(t *store.Topup) *paymentv1.Topup {
	expiresAt := ""
	if t.ExpiresAt != nil {
		expiresAt = t.ExpiresAt.UTC().Format(time.RFC3339Nano)
	}
	completedAt := ""
	if t.CompletedAt != nil {
		completedAt = t.CompletedAt.UTC().Format(time.RFC3339Nano)
	}
	metadata := make(map[string]string, len(t.ProviderMetadata))
	for key, value := range t.ProviderMetadata {
		metadata[key] = value
	}
	return &paymentv1.Topup{
		Id: t.ID, Kind: t.Kind, Plan: t.Plan, BuyerIdentity: t.BuyerIdentity, BuyerEmail: t.BuyerEmail,
		AmountUsd: t.AmountUSD, AmountCny: t.AmountCNY, Currency: t.Currency,
		CreditAmount: formatInt(t.CreditAmount), Environment: t.Environment, Status: t.Status,
		CheckoutUrl: t.CheckoutURL, ExpiresAt: expiresAt, OrderId: t.OrderID, PaymentId: t.PaymentID,
		CreatedAt: t.CreatedAt.UTC().Format(time.RFC3339Nano), CompletedAt: completedAt,
		Provider: t.Provider, ProviderSessionId: t.ProviderSessionID, ProviderMetadata: metadata,
		PointsPerUsd: formatInt(t.PointsPerUSD), UsdToCny: t.USDToCNY,
	}
}

func (s *Server) GetPaymentConfig(_ context.Context, _ *paymentv1.GetPaymentConfigRequest) (*paymentv1.PaymentConfig, error) {
	h := s.svc.Health(s.env)
	return &paymentv1.PaymentConfig{
		Provider: h.Provider, Strategy: h.Strategy, ConfigSource: h.ConfigSource,
		ProviderAvailable: h.ProviderAvailable, UsdToCny: h.USDToCNY,
		PointsPerUsd: formatInt(h.PointsPerUSD), AvailableProviders: h.AvailableProviders,
		ProviderCurrency: h.ProviderCurrency, Error: h.RouterError,
	}, nil
}

func formatInt(v int64) string { return strconv.FormatInt(v, 10) }
