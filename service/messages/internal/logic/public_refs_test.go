package logic

import (
	"context"
	"strings"
	"testing"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/publicid/pg"
	"github.com/wujunhui99/agents_im/service/messages/internal/svc"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

// fakeDirectory resolves the handful of refs these tests seed.
type fakeDirectory struct {
	accounts map[string]string // any ref -> internal
	groups   map[string]string
	messages map[string]string
}

func (f *fakeDirectory) Account(_ context.Context, ref string) (publicidpg.Resolved, error) {
	internal, ok := f.accounts[ref]
	if !ok {
		return publicidpg.Resolved{}, sqlx.ErrNotFound
	}
	return publicidpg.Resolved{Internal: internal, Public: ref}, nil
}

func (f *fakeDirectory) Group(_ context.Context, ref string) (publicidpg.Resolved, error) {
	internal, ok := f.groups[ref]
	if !ok {
		return publicidpg.Resolved{}, sqlx.ErrNotFound
	}
	return publicidpg.Resolved{Internal: internal, Public: ref}, nil
}

func (f *fakeDirectory) Message(_ context.Context, ref string) (publicidpg.Resolved, error) {
	internal, ok := f.messages[ref]
	if !ok {
		return publicidpg.Resolved{}, sqlx.ErrNotFound
	}
	return publicidpg.Resolved{Internal: internal, Public: ref}, nil
}

func (f *fakeDirectory) Media(_ context.Context, ref string) (publicidpg.Resolved, error) {
	return publicidpg.Resolved{Internal: ref, Public: ref}, nil
}

func (f *fakeDirectory) AccountPublicIDs(context.Context, []string) (map[string]string, error) {
	return map[string]string{}, nil
}

func (f *fakeDirectory) GroupPublicIDs(context.Context, []string) (map[string]string, error) {
	return map[string]string{}, nil
}

func (f *fakeDirectory) MessagePublicIDs(context.Context, []string) (map[string]string, error) {
	return map[string]string{}, nil
}

func testSvcCtx(dir svc.PublicIDDirectory) *svc.ServiceContext {
	return &svc.ServiceContext{Directory: dir}
}

func TestResolveAccountRefAcceptsPublicAndLegacyNumeric(t *testing.T) {
	ctx := context.Background()
	dir := &fakeDirectory{accounts: map[string]string{"hum_AAAAAAAAAAAAAAAAAAAAAA": "111"}}
	svcCtx := testSvcCtx(dir)

	got, err := resolveAccountRef(ctx, svcCtx, "hum_AAAAAAAAAAAAAAAAAAAAAA", "user_id")
	if err != nil || got != "111" {
		t.Fatalf("public ref resolve = %q, %v; want 111", got, err)
	}
	got, err = resolveAccountRef(ctx, svcCtx, "222", "user_id")
	if err != nil || got != "222" {
		t.Fatalf("legacy ref = %q, %v; want 222", got, err)
	}
	if _, err := resolveAccountRef(ctx, svcCtx, "hum_BBBBBBBBBBBBBBBBBBBBBB", "user_id"); err == nil {
		t.Fatal("unknown public ref must fail")
	} else if appErr := apperror.From(err); appErr.Code != apperror.CodeNotFound {
		t.Fatalf("unknown public ref code = %q, want NOT_FOUND", appErr.Code)
	}
}

func TestNormalizeConversationRefResolvesPublicComponents(t *testing.T) {
	ctx := context.Background()
	dir := &fakeDirectory{
		accounts: map[string]string{
			"hum_AAAAAAAAAAAAAAAAAAAAAA": "222",
			"hum_BBBBBBBBBBBBBBBBBBBBBB": "111",
		},
		groups: map[string]string{"grp_CCCCCCCCCCCCCCCCCCCCCC": "333"},
	}
	svcCtx := testSvcCtx(dir)

	got, err := normalizeConversationRef(ctx, svcCtx, "group:grp_CCCCCCCCCCCCCCCCCCCCCC")
	if err != nil || got != "group:333" {
		t.Fatalf("group conversation = %q, %v; want group:333", got, err)
	}
	got, err = normalizeConversationRef(ctx, svcCtx, "single:hum_AAAAAAAAAAAAAAAAAAAAAA:hum_BBBBBBBBBBBBBBBBBBBBBB")
	if err != nil || got != "single:111:222" {
		t.Fatalf("single conversation = %q, %v; want single:111:222", got, err)
	}
	got, err = normalizeConversationRef(ctx, svcCtx, "group:333")
	if err != nil || got != "group:333" {
		t.Fatalf("legacy group conversation = %q, %v", got, err)
	}
}

// TestNormalizeConversationRefNotFoundNamesTheArgument is the N2 regression: an
// unknown conversation must be reported as conversation_id, never as the
// internal user_id component.
func TestNormalizeConversationRefNotFoundNamesTheArgument(t *testing.T) {
	ctx := context.Background()
	dir := &fakeDirectory{accounts: map[string]string{"hum_AAAAAAAAAAAAAAAAAAAAAA": "222"}}
	svcCtx := testSvcCtx(dir)

	_, err := normalizeConversationRef(ctx, svcCtx, "single:hum_AAAAAAAAAAAAAAAAAAAAAA:hum_BBBBBBBBBBBBBBBBBBBBBB")
	if err == nil {
		t.Fatal("unknown conversation component must fail")
	}
	appErr := apperror.From(err)
	if appErr.Code != apperror.CodeNotFound {
		t.Fatalf("code = %q, want NOT_FOUND", appErr.Code)
	}
	if !strings.Contains(appErr.Message, "conversation_id not found") {
		t.Fatalf("message = %q, want conversation_id not found", appErr.Message)
	}
	if strings.Contains(appErr.Message, "user_id") {
		t.Fatalf("message = %q, must not name the internal user_id field", appErr.Message)
	}
}
