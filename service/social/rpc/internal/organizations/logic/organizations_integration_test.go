//go:build integration

package logic

import (
	"context"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wujunhui99/agents_im/service/social/rpc/internal/organizations/config"
	"github.com/wujunhui99/agents_im/service/social/rpc/internal/organizations/svc"
	orgpb "github.com/wujunhui99/agents_im_protocol/org/v1"
	"github.com/zeromicro/go-zero/core/stores/postgres"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// TestOrganizationMemberLimitUnderConcurrentJoins 是上限并发策略的数据库级验证：
// 40 个 goroutine 同时用同一个邀请码加入 max_members=5 的组织，每个事务都先
// SELECT ... FOR UPDATE 锁组织行再 count，最终 active 成员必须恰好是 5（owner + 4），
// 不能出现超卖。
//
// 需要 DATABASE_URL / AGENTS_IM_POSTGRES_DSN 指向已应用 001..033 的库：
//
//	DATABASE_URL=postgres://agents_im:agents_im@127.0.0.1:55432/agents_im \
//	  go test -tags integration ./service/social/rpc/internal/organizations/logic -run TestOrganizationMemberLimitUnderConcurrentJoins -count=1
func TestOrganizationMemberLimitUnderConcurrentJoins(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dsn = os.Getenv("AGENTS_IM_POSTGRES_DSN")
	}
	if dsn == "" {
		t.Skip("DATABASE_URL or AGENTS_IM_POSTGRES_DSN is required for organization concurrency integration test")
	}
	conn := postgres.New(dsn)
	ctx := context.Background()
	var hasTable bool
	if err := conn.QueryRowCtx(ctx, &hasTable, `
select exists(select 1 from information_schema.tables
              where table_schema='public' and table_name='organizations')`); err != nil {
		t.Fatalf("check organizations table: %v", err)
	}
	if !hasTable {
		t.Skip("migration 033_organizations.sql is not applied to this database")
	}

	svcCtx := svc.NewServiceContext(config.Config{
		DataSource:        dsn,
		DefaultMaxMembers: 200,
		MaxMembersHardCap: 1000,
	})

	uniq := time.Now().UnixNano()
	insertAccount := func(label string) (internal, public string) {
		t.Helper()
		internal = fmt.Sprintf("it-org-conc-%s-%d", label, uniq)
		if err := conn.QueryRowCtx(ctx, &public,
			`insert into accounts (account_id) values ($1) returning public_id`, internal); err != nil {
			t.Fatalf("insert account %s: %v", label, err)
		}
		return internal, public
	}
	ownerInternal, ownerPublic := insertAccount("owner")
	const maxMembers = 5
	const joiners = 40
	joinerPublic := make([]string, 0, joiners)
	joinerInternal := make([]string, 0, joiners)
	for i := 0; i < joiners; i++ {
		internal, public := insertAccount(fmt.Sprintf("joiner-%d", i))
		joinerInternal = append(joinerInternal, internal)
		joinerPublic = append(joinerPublic, public)
	}
	t.Cleanup(func() {
		cleanup := context.Background()
		_, _ = conn.ExecCtx(cleanup, `delete from organizations where created_by = $1`, ownerInternal)
		ids := append([]string{ownerInternal}, joinerInternal...)
		_, _ = conn.ExecCtx(cleanup, `delete from accounts where account_id = any($1::text[])`, ids)
	})

	created, err := NewCreateOrganizationLogic(ctx, svcCtx).CreateOrganization(&orgpb.CreateOrganizationRequest{
		CreatorAccountId: ownerPublic,
		Name:             "并发上限组织",
		MaxMembers:       maxMembers,
	})
	if err != nil {
		t.Fatalf("create organization: %v", err)
	}
	org := created.GetOrganization()
	var orgID int64
	if _, err := fmt.Sscan(org.GetOrgId(), &orgID); err != nil {
		t.Fatalf("parse org id %q: %v", org.GetOrgId(), err)
	}

	var (
		wg        sync.WaitGroup
		mu        sync.Mutex
		succeeded int
		limited   int
		other     []string
	)
	start := make(chan struct{})
	for _, public := range joinerPublic {
		wg.Add(1)
		go func(accountPublic string) {
			defer wg.Done()
			<-start
			_, err := NewJoinOrganizationLogic(context.Background(), svcCtx).JoinOrganization(&orgpb.JoinOrganizationRequest{
				AccountId:  accountPublic,
				InviteCode: org.GetInviteCode(),
			})
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				succeeded++
			default:
				st, _ := status.FromError(err)
				if st.Code() == codes.FailedPrecondition && strings.HasPrefix(st.Message(), "ORG_MEMBER_LIMIT_REACHED: ") {
					limited++
					return
				}
				other = append(other, fmt.Sprintf("%v: %v", st.Code(), err))
			}
		}(public)
	}
	close(start)
	wg.Wait()

	if len(other) > 0 {
		t.Fatalf("unexpected join errors: %v", other)
	}
	if succeeded != maxMembers-1 {
		t.Fatalf("successful joins = %d, want %d (owner + %d = max %d)", succeeded, maxMembers-1, maxMembers-1, maxMembers)
	}
	if limited != joiners-(maxMembers-1) {
		t.Fatalf("limit rejections = %d, want %d", limited, joiners-(maxMembers-1))
	}
	count, err := svcCtx.OrganizationMembersModel.CountActive(ctx, orgID)
	if err != nil {
		t.Fatalf("count active: %v", err)
	}
	if count != maxMembers {
		t.Fatalf("final active members = %d, want exactly %d (no oversell)", count, maxMembers)
	}

	// 组织详情（真实 DB）应返回 member_count=5 与 owner 角色。
	detail, err := NewGetOrganizationLogic(ctx, svcCtx).GetOrganization(&orgpb.GetOrganizationRequest{
		OrgId: org.GetPublicOrgId(), RequesterAccountId: ownerPublic,
	})
	if err != nil {
		t.Fatalf("get organization: %v", err)
	}
	if detail.GetOrganization().GetMemberCount() != maxMembers {
		t.Fatalf("detail member_count = %d, want %d", detail.GetOrganization().GetMemberCount(), maxMembers)
	}

	// 组织成员列表分页 + public id/kinds 走真实 directory。
	list, err := NewListMembersLogic(ctx, svcCtx).ListMembers(&orgpb.ListOrganizationMembersRequest{
		OrgId: org.GetPublicOrgId(), RequesterAccountId: ownerPublic, Limit: 2, Offset: 0,
	})
	if err != nil {
		t.Fatalf("list members: %v", err)
	}
	if list.GetTotal() != maxMembers || len(list.GetMembers()) != 2 {
		t.Fatalf("list total/len = %d/%d, want %d/2", list.GetTotal(), len(list.GetMembers()), maxMembers)
	}
	for _, member := range list.GetMembers() {
		if member.GetPublicAccountId() == "" || member.GetAccountKind() != "human" {
			t.Fatalf("member %s missing public id/kind: %+v", member.GetAccountId(), member)
		}
	}
}
