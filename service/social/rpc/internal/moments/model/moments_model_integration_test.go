//go:build integration

package model

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/zeromicro/go-zero/core/stores/postgres"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

// 集成测试：在临时 schema 里执行 040_moments.sql，验证动态/图片/点赞/评论的
// SQL 语义与可见性过滤。不会写入既有 public/uat 表。
//
//	DATABASE_URL=postgres://... go test -tags integration ./service/social/rpc/internal/moments/model -run TestMomentsModel -count=1
func TestMomentsModelIntegration(t *testing.T) {
	base := os.Getenv("DATABASE_URL")
	if base == "" {
		base = os.Getenv("AGENTS_IM_POSTGRES_DSN")
	}
	if base == "" {
		t.Skip("DATABASE_URL or AGENTS_IM_POSTGRES_DSN is required")
	}
	schema := fmt.Sprintf("moments_it_%d", time.Now().UnixNano())
	dsn := withSearchPath(base, schema)
	ctx := context.Background()

	admin := postgres.New(base)
	if _, err := admin.ExecCtx(ctx, "create schema "+schema); err != nil {
		t.Fatalf("create schema: %v", err)
	}
	t.Cleanup(func() {
		_, _ = admin.ExecCtx(context.Background(), "drop schema if exists "+schema+" cascade")
	})

	conn := postgres.New(dsn)
	applyMomentsMigration(t, ctx, conn)

	model := NewMomentsModel(conn)
	alice := "it-moments-alice"
	bob := "it-moments-bob"
	carol := "it-moments-carol"

	// 好友关系不在本 schema（social 域共享表）；ListFeed 的 friendIDs 由 logic 提供，
	// 这里直接验证 SQL 的 author/visibility 过滤。
	alicePublicID := insertMoment(t, ctx, model, alice, "alice friends", VisibilityFriends, []int64{9001, 9002})
	bobPublicID := insertMoment(t, ctx, model, bob, "bob public", VisibilityPublic, nil)
	carolPublicID := insertMoment(t, ctx, model, carol, "carol private", VisibilityPrivate, nil)

	// 1) 好友流：本人 + 好友的 public/friends；不含非好友、不含好友 private。
	feed, err := model.ListFeed(ctx, alice, []string{bob}, nil, 20)
	if err != nil {
		t.Fatalf("ListFeed: %v", err)
	}
	got := map[string]bool{}
	for _, row := range feed {
		got[row.PublicId] = true
	}
	if !got[alicePublicID] || !got[bobPublicID] {
		t.Fatalf("feed missing expected rows: %v", got)
	}
	if got[carolPublicID] {
		t.Fatalf("feed leaked non-friend/private row: %v", got)
	}

	// 2) keyset 分页：按 (created_at, id) 严格小于翻页，不重复不漏。
	first, err := model.ListFeed(ctx, alice, nil, nil, 1)
	if err != nil || len(first) != 1 {
		t.Fatalf("first page: %v %v", first, err)
	}
	cursor := &FeedCursor{CreatedAt: first[0].CreatedAt, Id: first[0].Id}
	second, err := model.ListFeed(ctx, alice, nil, cursor, 10)
	if err != nil {
		t.Fatalf("second page: %v", err)
	}
	for _, row := range second {
		if row.Id == first[0].Id {
			t.Fatalf("cursor returned duplicate row %d", row.Id)
		}
		if row.CreatedAt.After(first[0].CreatedAt) {
			t.Fatalf("cursor returned newer row %v", row.CreatedAt)
		}
	}

	// 3) 图片顺序。
	moment, err := model.FindByPublicID(ctx, alicePublicID)
	if err != nil {
		t.Fatalf("FindByPublicID: %v", err)
	}
	media, err := model.ListMedia(ctx, []int64{moment.Id})
	if err != nil {
		t.Fatalf("ListMedia: %v", err)
	}
	if len(media) != 2 || media[0].MediaId != 9001 || media[1].MediaId != 9002 {
		t.Fatalf("media order = %+v", media)
	}

	// 4) 点赞幂等 + 计数。
	if count, err := model.Like(ctx, moment.Id, bob); err != nil || count != 1 {
		t.Fatalf("like: count=%d err=%v", count, err)
	}
	if count, err := model.Like(ctx, moment.Id, bob); err != nil || count != 1 {
		t.Fatalf("like twice: count=%d err=%v", count, err)
	}
	if count, err := model.Like(ctx, moment.Id, alice); err != nil || count != 2 {
		t.Fatalf("like alice: count=%d err=%v", count, err)
	}
	liked, err := model.LikedBy(ctx, []int64{moment.Id}, bob)
	if err != nil || !liked[moment.Id] {
		t.Fatalf("LikedBy = %v %v", liked, err)
	}
	if count, err := model.Unlike(ctx, moment.Id, bob); err != nil || count != 1 {
		t.Fatalf("unlike: count=%d err=%v", count, err)
	}

	// 5) 评论 + 计数 + 软删动态后不可见。
	comment, count, err := model.CreateComment(ctx, moment.Id, bob, "nice")
	if err != nil || count != 1 || !strings.HasPrefix(comment.PublicId, "mcm_") {
		t.Fatalf("comment: %+v count=%d err=%v", comment, count, err)
	}
	if _, err := model.SoftDelete(ctx, moment.Id); err != nil {
		t.Fatalf("soft delete: %v", err)
	}
	if _, err := model.FindByID(ctx, moment.Id); err != ErrNotFound {
		t.Fatalf("deleted moment lookup err = %v, want ErrNotFound", err)
	}
}

func applyMomentsMigration(t *testing.T, ctx context.Context, conn sqlx.SqlConn) {
	t.Helper()
	path := filepath.Join("..", "..", "..", "..", "..", "..", "db", "migrations", "040_moments.sql")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read migration: %v", err)
	}
	for _, statement := range strings.Split(string(raw), ";\n") {
		statement = stripSQLComments(statement)
		if statement == "" {
			continue
		}
		if _, err := conn.ExecCtx(ctx, statement); err != nil {
			t.Fatalf("apply statement %q: %v", firstLine(statement), err)
		}
	}
}

// stripSQLComments 去掉整行注释（迁移文件头与分段注释），返回可执行 SQL。
func stripSQLComments(value string) string {
	lines := strings.Split(value, "\n")
	kept := lines[:0]
	for _, line := range lines {
		if strings.HasPrefix(strings.TrimSpace(line), "--") {
			continue
		}
		kept = append(kept, line)
	}
	return strings.TrimSpace(strings.Join(kept, "\n"))
}

func firstLine(value string) string {
	if index := strings.IndexByte(value, '\n'); index >= 0 {
		return value[:index]
	}
	return value
}

func insertMoment(t *testing.T, ctx context.Context, model MomentsModel, author, content string, visibility int64, mediaIDs []int64) string {
	t.Helper()
	row, err := model.CreateMoment(ctx, author, content, visibility, mediaIDs)
	if err != nil {
		t.Fatalf("CreateMoment(%s): %v", author, err)
	}
	if !strings.HasPrefix(row.PublicId, "mom_") {
		t.Fatalf("public id = %q, want mom_ prefix", row.PublicId)
	}
	return row.PublicId
}

func withSearchPath(dsn, schema string) string {
	sep := "?"
	if strings.Contains(dsn, "?") {
		sep = "&"
	}
	return dsn + sep + "search_path=" + schema + ",public,uat"
}
