package errormap_test

import (
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/wujunhui99/agents_im/pkg/apperror"

	domainerrors "github.com/wujunhui99/agents_im/service/messages/internal/domain/errors"
	"github.com/wujunhui99/agents_im/service/messages/internal/infrastructure/errormap"
	msgmodel "github.com/wujunhui99/agents_im/service/messages/internal/model"
)

func TestFromStorageErrorClassifies(t *testing.T) {
	if err := errormap.FromStorageError(msgmodel.ErrNotFound); !errors.Is(err, domainerrors.ErrNotFound) {
		t.Fatalf("ErrNotFound mapped to %v", err)
	}

	unique := &pgconn.PgError{Code: "23505", Message: "duplicate key"}
	mapped := errormap.FromStorageError(unique)
	if domainerrors.CodeOf(mapped) != domainerrors.CodeInternal {
		t.Fatalf("23505 code = %v, want internal", domainerrors.CodeOf(mapped))
	}
	if !errors.Is(mapped, unique) {
		t.Fatal("internal mapping must keep the cause")
	}

	conflict := errormap.FromStorageError(apperror.AlreadyExists("idempotency conflict"))
	if domainerrors.CodeOf(conflict) != domainerrors.CodeAlreadyExists || conflict.Error() != "idempotency conflict" {
		t.Fatalf("apperror mapping = %v/%q", domainerrors.CodeOf(conflict), conflict.Error())
	}
}

func TestFromAppErrorPreservesClassAndMessage(t *testing.T) {
	cases := []struct {
		err  error
		code domainerrors.Code
	}{
		{err: apperror.InvalidArgument("bad"), code: domainerrors.CodeInvalidArgument},
		{err: apperror.Unauthenticated("auth"), code: domainerrors.CodeUnauthenticated},
		{err: apperror.Forbidden("no"), code: domainerrors.CodeForbidden},
		{err: apperror.NotFound("gone"), code: domainerrors.CodeNotFound},
		{err: apperror.AlreadyExists("dup"), code: domainerrors.CodeAlreadyExists},
		{err: apperror.RateLimited("slow"), code: domainerrors.CodeRateLimited},
		{err: apperror.ServiceUnavailable("down"), code: domainerrors.CodeUnavailable},
		{err: apperror.Internal("boom"), code: domainerrors.CodeInternal},
	}
	for _, testCase := range cases {
		mapped := errormap.FromAppError(testCase.err)
		if got := domainerrors.CodeOf(mapped); got != testCase.code {
			t.Fatalf("%v mapped to %v, want %v", testCase.err, got, testCase.code)
		}
	}
}
