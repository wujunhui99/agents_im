package logic

import (
	"context"
	"testing"

	"github.com/wujunhui99/agents_im/service/identity/rpc/internal/user/model"
	userpb "github.com/wujunhui99/agents_im_protocol/user/v1"
)

func TestCreateTestAccountCreatesTestTypeWithNormalizedEmail(t *testing.T) {
	ctx := context.Background()
	store := newFakeStore()
	svcCtx := newTestSvc(store, &fakeAvatarValidator{})

	resp, err := NewCreateTestAccountLogic(ctx, svcCtx).CreateTestAccount(&userpb.CreateTestAccountRequest{
		Email:       "Test_User1@Example.Test",
		DisplayName: "测试账户一号",
	})
	if err != nil {
		t.Fatalf("CreateTestAccount: %v", err)
	}
	if resp.GetAlreadyExists() {
		t.Fatal("first create should not report already_exists")
	}
	user := resp.GetUser()
	if got := user.GetAccountType(); got != "test" {
		t.Fatalf("account_type = %q, want test", got)
	}
	if got := user.GetEmail(); got != "test_user1@example.test" {
		t.Fatalf("email = %q, want lowercased test_user1@example.test", got)
	}
	if rec := store.byID[user.GetUserId()]; rec == nil || rec.AccountType != model.AccountTypeTest {
		t.Fatalf("stored account_type should be %d (test)", model.AccountTypeTest)
	}
}

func TestCreateTestAccountIsIdempotentForExistingTestAccount(t *testing.T) {
	ctx := context.Background()
	store := newFakeStore()
	svcCtx := newTestSvc(store, &fakeAvatarValidator{})

	first, err := NewCreateTestAccountLogic(ctx, svcCtx).CreateTestAccount(&userpb.CreateTestAccountRequest{Email: "tester@test.local"})
	if err != nil {
		t.Fatalf("first CreateTestAccount: %v", err)
	}
	// 大小写不同但归一化后同一邮箱：仍应幂等。
	second, err := NewCreateTestAccountLogic(ctx, svcCtx).CreateTestAccount(&userpb.CreateTestAccountRequest{Email: "TESTER@test.local"})
	if err != nil {
		t.Fatalf("second CreateTestAccount: %v", err)
	}
	if !second.GetAlreadyExists() {
		t.Fatal("second create should report already_exists")
	}
	if first.GetUser().GetUserId() != second.GetUser().GetUserId() {
		t.Fatal("second create should return the same account")
	}
}

func TestCreateTestAccountRejectsNonTestEmailConflict(t *testing.T) {
	ctx := context.Background()
	store := newFakeStore()
	svcCtx := newTestSvc(store, &fakeAvatarValidator{})

	if _, err := NewCreateUserLogic(ctx, svcCtx).CreateUser(&userpb.CreateUserRequest{
		Email:       "normal_user@example.test",
		DisplayName: "普通用户",
		AccountType: "user",
	}); err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	if _, err := NewCreateTestAccountLogic(ctx, svcCtx).CreateTestAccount(&userpb.CreateTestAccountRequest{Email: "normal_user@example.test"}); err == nil {
		t.Fatal("creating a test account over an existing user email should fail")
	}
}

func TestCreateTestAccountSynthesizesEmailFromDisplayName(t *testing.T) {
	ctx := context.Background()
	store := newFakeStore()
	svcCtx := newTestSvc(store, &fakeAvatarValidator{})

	resp, err := NewCreateTestAccountLogic(ctx, svcCtx).CreateTestAccount(&userpb.CreateTestAccountRequest{DisplayName: "Tester Two"})
	if err != nil {
		t.Fatalf("CreateTestAccount: %v", err)
	}
	if got := resp.GetUser().GetEmail(); got != "tester_two@test.local" {
		t.Fatalf("email = %q, want synthesized tester_two@test.local", got)
	}
	if got := resp.GetUser().GetDisplayName(); got != "Tester Two" {
		t.Fatalf("display_name = %q, want provided name", got)
	}
}

func TestCreateTestAccountRequiresEmailOrDisplayName(t *testing.T) {
	ctx := context.Background()
	svcCtx := newTestSvc(newFakeStore(), &fakeAvatarValidator{})
	if _, err := NewCreateTestAccountLogic(ctx, svcCtx).CreateTestAccount(&userpb.CreateTestAccountRequest{}); err == nil {
		t.Fatal("empty request should fail")
	}
}
