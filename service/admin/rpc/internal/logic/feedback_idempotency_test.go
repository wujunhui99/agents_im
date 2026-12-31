package logic

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/service/admin/rpc/internal/feedbackstore"
	"github.com/wujunhui99/agents_im/service/admin/rpc/internal/svc"
	"github.com/wujunhui99/agents_im_protocol/admin/v1"
)

func feedbackRequest(userID, key, title string) *admin.FeedbackCreateRequest {
	return &admin.FeedbackCreateRequest{
		UserId:          userID,
		Category:        "bug",
		Title:           title,
		Content:         "details",
		ClientRequestId: key,
	}
}

func TestCreateFeedbackIdempotencyAndDailyQuota(t *testing.T) {
	ctx := context.Background()
	store := feedbackstore.NewMemoryStore()
	l := NewCreateFeedbackLogic(ctx, &svc.ServiceContext{Feedback: store})

	first, err := l.CreateFeedback(feedbackRequest("1001", "k-1", "first title"))
	if err != nil {
		t.Fatalf("first feedback: %v", err)
	}
	if first.GetDeduplicated() {
		t.Fatal("first submission must not be deduplicated")
	}
	replay, err := l.CreateFeedback(feedbackRequest("1001", "k-1", "changed title"))
	if err != nil {
		t.Fatalf("idempotent replay: %v", err)
	}
	if replay.GetFeedbackId() != first.GetFeedbackId() || !replay.GetDeduplicated() {
		t.Fatalf("replay response = %+v, want original %s deduplicated", replay, first.GetFeedbackId())
	}
	stored, err := store.GetFeedback(ctx, first.GetFeedbackId())
	if err != nil {
		t.Fatalf("get stored feedback: %v", err)
	}
	if stored.Title != "first title" {
		t.Fatalf("replay overwrote original feedback title: %q", stored.Title)
	}

	for i := 2; i <= 20; i++ {
		resp, err := l.CreateFeedback(feedbackRequest("1001", "k-"+itoa(i), "ticket"))
		if err != nil {
			t.Fatalf("feedback %d: %v", i, err)
		}
		if resp.GetDeduplicated() {
			t.Fatalf("feedback %d unexpectedly deduplicated", i)
		}
	}
	if _, err := l.CreateFeedback(feedbackRequest("1001", "k-21", "over quota")); codeOf(t, err) != apperror.CodeRateLimited {
		t.Fatalf("21st daily feedback = %v, want RATE_LIMITED", err)
	}
	overQuotaReplay, err := l.CreateFeedback(feedbackRequest("1001", "k-1", "over quota replay"))
	if err != nil || !overQuotaReplay.GetDeduplicated() || overQuotaReplay.GetFeedbackId() != first.GetFeedbackId() {
		t.Fatalf("dedup replay over quota = %+v err=%v, want original ticket", overQuotaReplay, err)
	}
	otherUser, err := l.CreateFeedback(feedbackRequest("1002", "k-1", "other user"))
	if err != nil || otherUser.GetDeduplicated() {
		t.Fatalf("other user same client_request_id = %+v err=%v, want new ticket", otherUser, err)
	}

	longKey := feedbackRequest("1002", strings.Repeat("x", 65), "long key")
	if _, err := l.CreateFeedback(longKey); codeOf(t, err) != apperror.CodeInvalidArgument {
		t.Fatalf("65-char client_request_id = %v, want INVALID_ARGUMENT", err)
	}
	blankKey := feedbackRequest("1002", "   ", "blank key")
	if _, err := l.CreateFeedback(blankKey); codeOf(t, err) != apperror.CodeInvalidArgument {
		t.Fatalf("blank client_request_id = %v, want INVALID_ARGUMENT", err)
	}
	longTitle := feedbackRequest("1002", "k-long-title", strings.Repeat("x", 201))
	if _, err := l.CreateFeedback(longTitle); codeOf(t, err) != apperror.CodeInvalidArgument {
		t.Fatalf("201-char title = %v, want INVALID_ARGUMENT", err)
	}
	longContent := feedbackRequest("1002", "k-long-content", "title")
	longContent.Content = strings.Repeat("x", 10001)
	if _, err := l.CreateFeedback(longContent); codeOf(t, err) != apperror.CodeInvalidArgument {
		t.Fatalf("10001-char content = %v, want INVALID_ARGUMENT", err)
	}
}

func TestMcpFeedbackDayStartUsesAsiaShanghai(t *testing.T) {
	loc := time.FixedZone("Asia/Shanghai", 8*60*60)
	day := time.Date(2026, 12, 31, 0, 0, 0, 0, loc)
	cases := []struct {
		now  time.Time
		want time.Time
	}{
		{now: time.Date(2026, 12, 31, 15, 59, 59, 0, time.UTC), want: day},
		{now: time.Date(2026, 12, 31, 16, 0, 0, 0, time.UTC), want: day.Add(24 * time.Hour)},
		{now: time.Date(2026, 12, 31, 23, 59, 59, 0, loc), want: day},
	}
	for _, tc := range cases {
		if got := mcpFeedbackDayStart(tc.now); !got.Equal(tc.want) {
			t.Fatalf("mcpFeedbackDayStart(%s) = %s, want %s", tc.now, got, tc.want)
		}
	}
}

func itoa(v int) string {
	const digits = "0123456789"
	if v < 10 {
		return string(digits[v])
	}
	return itoa(v/10) + string(digits[v%10])
}
