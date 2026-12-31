package logic

import (
	"context"
	"testing"
	"time"

	sharemodel "github.com/wujunhui99/agents_im/pkg/model"
	"github.com/wujunhui99/agents_im/service/identity/rpc/internal/user/model"
	userpb "github.com/wujunhui99/agents_im_protocol/user/v1"
)

func TestGetAccountStatsCountsOnlyHumanAccountsByShanghaiDay(t *testing.T) {
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatalf("load timezone: %v", err)
	}
	now := time.Now().In(loc)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	store := newFakeStore()
	store.byID["user-today"] = &model.AccountProfile{AccountID: "user-today", AccountType: sharemodel.AccountTypeDBUser, AccountCreatedAt: today.Add(time.Hour)}
	store.byID["test-today"] = &model.AccountProfile{AccountID: "test-today", AccountType: sharemodel.AccountTypeDBTest, AccountCreatedAt: today.Add(2 * time.Hour)}
	store.byID["admin-today"] = &model.AccountProfile{AccountID: "admin-today", AccountType: sharemodel.AccountTypeDBAdmin, AccountCreatedAt: today.Add(3 * time.Hour)}
	store.byID["agent-today"] = &model.AccountProfile{AccountID: "agent-today", AccountType: sharemodel.AccountTypeDBAgent, AccountCreatedAt: today.Add(4 * time.Hour)}
	store.byID["user-yesterday"] = &model.AccountProfile{AccountID: "user-yesterday", AccountType: sharemodel.AccountTypeDBUser, AccountCreatedAt: today.AddDate(0, 0, -1).Add(12 * time.Hour)}
	store.byID["user-old"] = &model.AccountProfile{AccountID: "user-old", AccountType: sharemodel.AccountTypeDBUser, AccountCreatedAt: today.AddDate(0, 0, -10)}
	svcCtx := newTestSvc(store, &fakeAvatarValidator{})

	resp, err := NewGetAccountStatsLogic(context.Background(), svcCtx).GetAccountStats(&userpb.GetAccountStatsRequest{Days: 3})
	if err != nil {
		t.Fatalf("GetAccountStats: %v", err)
	}
	if resp.GetHumanTotal() != 5 {
		t.Fatalf("human_total = %d, want 5 (agent excluded)", resp.GetHumanTotal())
	}
	daily := resp.GetDailyNewHumans()
	if len(daily) != 3 {
		t.Fatalf("daily rows = %d, want 3", len(daily))
	}
	wantDates := []string{today.AddDate(0, 0, -2).Format("2006-01-02"), today.AddDate(0, 0, -1).Format("2006-01-02"), today.Format("2006-01-02")}
	wantCounts := []int64{0, 1, 3}
	for i, row := range daily {
		if row.GetDate() != wantDates[i] || row.GetCount() != wantCounts[i] {
			t.Fatalf("daily[%d] = (%s,%d), want (%s,%d)", i, row.GetDate(), row.GetCount(), wantDates[i], wantCounts[i])
		}
	}
}

func TestGetAccountStatsNormalizesDays(t *testing.T) {
	ctx := context.Background()
	svcCtx := newTestSvc(newFakeStore(), &fakeAvatarValidator{})

	defaultResp, err := NewGetAccountStatsLogic(ctx, svcCtx).GetAccountStats(&userpb.GetAccountStatsRequest{})
	if err != nil {
		t.Fatalf("GetAccountStats default: %v", err)
	}
	if got := len(defaultResp.GetDailyNewHumans()); got != defaultAccountStatsDays {
		t.Fatalf("default days = %d, want %d", got, defaultAccountStatsDays)
	}

	cappedResp, err := NewGetAccountStatsLogic(ctx, svcCtx).GetAccountStats(&userpb.GetAccountStatsRequest{Days: 999})
	if err != nil {
		t.Fatalf("GetAccountStats capped: %v", err)
	}
	if got := len(cappedResp.GetDailyNewHumans()); got != maxAccountStatsDays {
		t.Fatalf("capped days = %d, want %d", got, maxAccountStatsDays)
	}
}
