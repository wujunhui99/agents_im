package feedbackstore

import (
	"context"
	"testing"
	"time"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/model"
)

func TestMemoryStoreQuotaResetsOnNaturalDayBoundary(t *testing.T) {
	ctx := context.Background()
	loc := time.FixedZone("Asia/Shanghai", 8*60*60)
	day1 := time.Date(2026, 12, 31, 0, 0, 0, 0, loc)
	store := NewMemoryStore()
	store.now = func() time.Time { return time.Date(2026, 12, 31, 23, 59, 59, 0, loc) }
	feedback := func(key string) model.Feedback {
		return model.Feedback{UserID: "u1", Category: model.FeedbackCategoryBug, Title: "t", Content: "c", ClientRequestID: key}
	}

	if _, dedup, err := store.CreateFeedbackIdempotent(ctx, feedback("k1"), Quota{Max: 1, Since: day1}); err != nil || dedup {
		t.Fatalf("first create = dedup:%v err:%v", dedup, err)
	}
	if _, _, err := store.CreateFeedbackIdempotent(ctx, feedback("k2"), Quota{Max: 1, Since: day1}); apperror.From(err).Code != apperror.CodeRateLimited {
		t.Fatalf("same-day second ticket = %v, want RATE_LIMITED", err)
	}
	store.now = func() time.Time { return day1.Add(24 * time.Hour) }
	nextDay := day1.Add(24 * time.Hour)
	if _, dedup, err := store.CreateFeedbackIdempotent(ctx, feedback("k2"), Quota{Max: 1, Since: nextDay}); err != nil || dedup {
		t.Fatalf("next-day create = dedup:%v err:%v", dedup, err)
	}
	if existing, dedup, err := store.CreateFeedbackIdempotent(ctx, feedback("k1"), Quota{Max: 1, Since: nextDay}); err != nil || !dedup || existing.Title != "t" {
		t.Fatalf("replay over day boundary = %+v dedup:%v err:%v", existing, dedup, err)
	}
}
