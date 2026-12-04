//go:build integration

package logic

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"

	"github.com/wujunhui99/agents_im/pkg/auth/token"
	"github.com/wujunhui99/agents_im/service/identity/rpc/internal/auth/model"
	"github.com/wujunhui99/agents_im/service/identity/rpc/internal/auth/svc"
	"github.com/wujunhui99/agents_im/service/identity/rpc/userclient"
	authpb "github.com/wujunhui99/agents_im_protocol/auth/v1"
	"github.com/zeromicro/go-zero/core/stores/postgres"
	"google.golang.org/grpc/codes"
)

// TestLoginWithEmailAgainstPostgres 用真实 PG 凭据 + 真实 token manager 跑登录：
// 大小写归一化后命中、错误密码/未知邮箱同一失败文案。需要已迁移的本地 PG：
//
//	DATABASE_URL=postgres://agents_im:agents_im@127.0.0.1:55432/agents_im \
//	  go test -tags integration ./service/identity/rpc/internal/auth/logic -run LoginWithEmail
func TestLoginWithEmailAgainstPostgres(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dsn = os.Getenv("AGENTS_IM_POSTGRES_DSN")
	}
	if dsn == "" {
		t.Skip("DATABASE_URL or AGENTS_IM_POSTGRES_DSN is required for integration tests")
	}
	ctx := context.Background()
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()

	base := time.Now().UnixNano() % 1_000_000_000
	accountID := fmt.Sprintf("it704_login_%d", base)
	email := fmt.Sprintf("it704_login_%d@test.local", base)
	if _, err := db.ExecContext(ctx,
		`insert into accounts (account_id, email_normalized) values ($1, $2)`, accountID, email); err != nil {
		t.Fatalf("seed account: %v", err)
	}
	t.Cleanup(func() {
		_, _ = db.ExecContext(context.Background(), `delete from auth_credentials where account_id = $1`, accountID)
		_, _ = db.ExecContext(context.Background(), `delete from accounts where account_id = $1`, accountID)
	})
	if _, err := db.ExecContext(ctx,
		`insert into auth_credentials (account_id, password_hash, password_algo) values ($1, $2, $3)`,
		accountID, mustBcrypt(t, "correct-horse"), model.PasswordAlgoBcrypt); err != nil {
		t.Fatalf("seed credential: %v", err)
	}

	svcCtx := &svc.ServiceContext{
		Tokens:      token.NewHMACTokenManager("integration-secret", time.Hour),
		Sessions:    &testSessionStore{active: map[string]string{}},
		Credentials: model.NewAuthCredentialsModel(postgres.New(dsn)),
		Users: &stubUserRPC{byID: &userclient.UserResponse{User: &userclient.UserEntity{
			UserId:      accountID,
			Email:       email,
			DisplayName: "Integration Login",
		}}},
	}
	login := NewLoginLogic(ctx, svcCtx)

	// 大小写/空白归一化后命中。
	resp, err := login.Login(&authpb.LoginRequest{Email: "  " + fmt.Sprintf("IT704_LOGIN_%d@TEST.LOCAL", base) + " ", Password: "correct-horse", Device: "it"})
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	if resp.GetUserId() != accountID || resp.GetEmail() != email || resp.GetToken() == "" {
		t.Fatalf("unexpected login response: %+v", resp)
	}

	// 错误密码与未知邮箱必须返回同一条失败文案。
	wrongPassword, err := login.Login(&authpb.LoginRequest{Email: email, Password: "wrong-password"})
	if codeOf(err) != codes.Unauthenticated || wrongPassword != nil {
		t.Fatalf("wrong password = (%v, %v), want Unauthenticated", wrongPassword, codeOf(err))
	}
	unknown, err := login.Login(&authpb.LoginRequest{Email: fmt.Sprintf("missing_%d@test.local", base), Password: "correct-horse"})
	if codeOf(err) != codes.Unauthenticated || unknown != nil {
		t.Fatalf("unknown email = (%v, %v), want Unauthenticated", unknown, codeOf(err))
	}
}
