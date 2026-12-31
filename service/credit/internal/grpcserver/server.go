// Package grpcserver exposes CreditService.Grant to internal callers (the
// payment service) over gRPC. It wraps the exact same validated Grant operation
// as the existing admin REST endpoint; the REST API stays available unchanged.
package grpcserver

import (
	"context"
	"crypto/subtle"
	"strings"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/wujunhui99/agents_im/pkg/rpcerror"
	"github.com/wujunhui99/agents_im/service/credit/internal/credit"
	creditv1 "github.com/wujunhui99/agents_im/service/credit/pb/creditv1"
)

// Server implements credit.v1.Credit.
type Server struct {
	creditv1.UnimplementedCreditServer
	service       *credit.Service
	internalToken string
}

func New(service *credit.Service, internalToken string) *Server {
	return &Server{service: service, internalToken: internalToken}
}

func (s *Server) authorize(ctx context.Context) error {
	if strings.TrimSpace(s.internalToken) == "" {
		return status.Error(codes.Unauthenticated, "credit internal token is not configured")
	}
	md, ok := metadata.FromIncomingContext(ctx)
	if !ok {
		return status.Error(codes.Unauthenticated, "missing internal credentials")
	}
	values := md.Get("x-internal-token")
	if len(values) == 0 || subtle.ConstantTimeCompare([]byte(values[0]), []byte(s.internalToken)) != 1 {
		return status.Error(codes.Unauthenticated, "invalid internal token")
	}
	return nil
}

func (s *Server) Grant(ctx context.Context, req *creditv1.GrantRequest) (*creditv1.GrantResponse, error) {
	if err := s.authorize(ctx); err != nil {
		return nil, err
	}
	var expiresAt *time.Time
	if raw := strings.TrimSpace(req.GetExpiresAt()); raw != "" {
		parsed, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			return nil, status.Error(codes.InvalidArgument, "expires_at must be RFC3339")
		}
		expiresAt = &parsed
	}
	result, err := s.service.Grant(ctx, credit.GrantInput{
		OwnerType:      req.GetOwnerType(),
		OwnerID:        req.GetOwnerId(),
		Currency:       req.GetCurrency(),
		Amount:         req.GetAmount(),
		GrantKind:      req.GetGrantKind(),
		ExpiresInDays:  int(req.GetExpiresInDays()),
		ExpiresAt:      expiresAt,
		Reason:         req.GetReason(),
		IdempotencyKey: req.GetIdempotencyKey(),
		OperatorID:     req.GetOperatorId(),
	})
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	return &creditv1.GrantResponse{
		GrantId:   result.Grant.GrantID,
		AccountId: result.Account.AccountID,
		Replayed:  result.Replayed,
		Amount:    result.Grant.Amount,
		GrantKind: result.Grant.GrantKind,
		Status:    result.Grant.Status,
	}, nil
}
