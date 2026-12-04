//go:build integration

package model_test

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/wujunhui99/agents_im/service/identity/rpc/internal/user/model"
	"github.com/zeromicro/go-zero/core/stores/postgres"
)

// TestAccountProfileReadPathsResolvePublicIDs exercises the real SQL added for
// issue #704: accounts.public_id projection, the media_objects join for the
// public avatar id, and the internal-or-public lookup used by GetUserByID /
// GetUsersByIDs.
func TestAccountProfileReadPathsResolvePublicIDs(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dsn = os.Getenv("AGENTS_IM_POSTGRES_DSN")
	}
	if dsn == "" {
		t.Skip("DATABASE_URL or AGENTS_IM_POSTGRES_DSN is required for model integration tests")
	}
	ctx := context.Background()
	conn := postgres.New(dsn)
	accounts := model.NewAccountsModel(conn)

	uniq := time.Now().UnixNano()
	accountID := fmt.Sprintf("it-publicid-account-%d", uniq)
	mediaID := uniq
	t.Cleanup(func() {
		_, _ = conn.ExecCtx(context.Background(), `delete from profiles where account_id = $1`, accountID)
		_, _ = conn.ExecCtx(context.Background(), `delete from accounts where account_id = $1`, accountID)
		_, _ = conn.ExecCtx(context.Background(), `delete from media_objects where media_id = $1`, mediaID)
	})
	if _, err := conn.ExecCtx(ctx, `insert into accounts (account_id) values ($1)`, accountID); err != nil {
		t.Fatalf("insert account: %v", err)
	}
	var publicAccountID string
	if err := conn.QueryRowCtx(ctx, &publicAccountID, `select public_id from accounts where account_id = $1`, accountID); err != nil {
		t.Fatalf("read public_id: %v", err)
	}
	if _, err := conn.ExecCtx(ctx, `
insert into media_objects (media_id, bucket, object_key, content_type, size_bytes, purpose, status)
values ($1, 'b', $2, 'image/png', 1, 1, 2)`, mediaID, fmt.Sprintf("it/%d", mediaID)); err != nil {
		t.Fatalf("insert media: %v", err)
	}
	if _, err := conn.ExecCtx(ctx, `
insert into profiles (account_id, display_name, name, avatar_media_id)
values ($1, $2, $2, $3)`, accountID, "Public ID", mediaID); err != nil {
		t.Fatalf("insert profile: %v", err)
	}
	var publicMediaID string
	if err := conn.QueryRowCtx(ctx, &publicMediaID, `select public_id from media_objects where media_id = $1`, mediaID); err != nil {
		t.Fatalf("read media public_id: %v", err)
	}

	for _, ref := range []string{accountID, publicAccountID} {
		profile, err := accounts.FindAccountProfileByID(ctx, ref)
		if err != nil {
			t.Fatalf("FindAccountProfileByID(%q): %v", ref, err)
		}
		if profile.AccountID != accountID || profile.PublicID != publicAccountID {
			t.Fatalf("FindAccountProfileByID(%q) = %+v", ref, profile)
		}
		if profile.AvatarPublicID != publicMediaID {
			t.Fatalf("avatar public id = %q, want %q", profile.AvatarPublicID, publicMediaID)
		}
	}

	profiles, err := accounts.ListAccountProfilesByIDs(ctx, []string{accountID, publicAccountID})
	if err != nil {
		t.Fatalf("ListAccountProfilesByIDs: %v", err)
	}
	if len(profiles) != 1 {
		t.Fatalf("mixed internal/public refs returned %d rows, want 1", len(profiles))
	}
}
