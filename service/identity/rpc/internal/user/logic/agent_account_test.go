package logic

import (
	"context"
	"strings"
	"testing"

	"github.com/wujunhui99/agents_im/service/identity/rpc/internal/user/svc"
	userpb "github.com/wujunhui99/agents_im_protocol/user/v1"
)

func newAgentAwareSvc(store *fakeStore) (*svc.ServiceContext, *fakeAgentProfiles) {
	agentProfiles := newFakeAgentProfilesModel(store)
	return &svc.ServiceContext{
		Accounts:      newFakeAccountsModel(store),
		Profiles:      newFakeProfilesModel(store),
		AgentProfiles: agentProfiles,
	}, agentProfiles
}

// 同一邮箱的人类与 Agent 可以并存；public_id 前缀按类型区分；Agent 写
// agent_profiles，人类不写。旧 GetUserByEmail 只返回人类账号（兼容语义）。
func TestHumanAndAgentCanShareEmailWithDistinctPrefixes(t *testing.T) {
	ctx := context.Background()
	store := newFakeStore()
	svcCtx, agentProfiles := newAgentAwareSvc(store)

	const email = "shared@example.test"
	human, err := NewCreateUserLogic(ctx, svcCtx).CreateUser(&userpb.CreateUserRequest{
		Email:       email,
		DisplayName: "Human",
	})
	if err != nil {
		t.Fatalf("create human: %v", err)
	}
	agent, err := NewCreateUserLogic(ctx, svcCtx).CreateUser(&userpb.CreateUserRequest{
		Email:        email,
		DisplayName:  "Agent",
		AccountType:  "agent",
		Description:  "research agent",
		Capabilities: []string{"chat", "tools"},
		Model:        "test-model",
		Metadata:     map[string]string{"team": "research"},
	})
	if err != nil {
		t.Fatalf("create agent: %v", err)
	}

	humanID := human.GetUser().GetUserId()
	agentID := agent.GetUser().GetUserId()
	if humanID == agentID {
		t.Fatal("human and agent must be distinct accounts")
	}
	if got := human.GetUser().GetPublicUserId(); !strings.HasPrefix(got, "hum_") {
		t.Fatalf("human public id = %q, want hum_ prefix", got)
	}
	if got := agent.GetUser().GetPublicUserId(); !strings.HasPrefix(got, "agt_") {
		t.Fatalf("agent public id = %q, want agt_ prefix", got)
	}
	if got := agent.GetUser().GetAccountType(); got != "agent" {
		t.Fatalf("agent account_type = %q, want agent", got)
	}
	if _, ok := agentProfiles.rows[agentID]; !ok {
		t.Fatal("agent_profiles row was not written for agent account")
	}
	if _, ok := agentProfiles.rows[humanID]; ok {
		t.Fatal("agent_profiles row must not be written for human account")
	}

	byHuman, err := NewGetAccountByEmailLogic(ctx, svcCtx).GetAccountByEmail(&userpb.GetAccountByEmailRequest{
		Email:       email,
		AccountType: "human",
	})
	if err != nil {
		t.Fatalf("GetAccountByEmail(human): %v", err)
	}
	if byHuman.GetUser().GetUserId() != humanID {
		t.Fatalf("typed human lookup = %q, want %q", byHuman.GetUser().GetUserId(), humanID)
	}
	byAgent, err := NewGetAccountByEmailLogic(ctx, svcCtx).GetAccountByEmail(&userpb.GetAccountByEmailRequest{
		Email:       email,
		AccountType: "agent",
	})
	if err != nil {
		t.Fatalf("GetAccountByEmail(agent): %v", err)
	}
	if byAgent.GetUser().GetUserId() != agentID {
		t.Fatalf("typed agent lookup = %q, want %q", byAgent.GetUser().GetUserId(), agentID)
	}

	// 旧 API 兼容：只返回人类，不会误把 Agent 当人类返回。
	legacy, err := NewGetUserByEmailLogic(ctx, svcCtx).GetUserByEmail(&userpb.GetUserByEmailRequest{Email: email})
	if err != nil {
		t.Fatalf("legacy GetUserByEmail: %v", err)
	}
	if legacy.GetUser().GetUserId() != humanID {
		t.Fatalf("legacy lookup = %q, want human %q", legacy.GetUser().GetUserId(), humanID)
	}

	// 未带 account_type 的新查询必须失败（不允许歧义查询）。
	if _, err := NewGetAccountByEmailLogic(ctx, svcCtx).GetAccountByEmail(&userpb.GetAccountByEmailRequest{Email: email}); err == nil {
		t.Fatal("typed lookup without account_type must fail")
	}
}

// 旧 GetUserByEmail 对 Agent-only 邮箱仍应返回该 Agent（032 之前的行为），
// 同邮箱 human+agent 时优先 human；新调用方必须用 typed API。
func TestLegacyGetUserByEmailFallsBackToAgentOnly(t *testing.T) {
	ctx := context.Background()
	store := newFakeStore()
	svcCtx, _ := newAgentAwareSvc(store)

	const email = "agent-only@example.test"
	agent, err := NewCreateUserLogic(ctx, svcCtx).CreateUser(&userpb.CreateUserRequest{
		Email: email, DisplayName: "Agent Only", AccountType: "agent",
	})
	if err != nil {
		t.Fatalf("create agent: %v", err)
	}
	legacy, err := NewGetUserByEmailLogic(ctx, svcCtx).GetUserByEmail(&userpb.GetUserByEmailRequest{Email: email})
	if err != nil {
		t.Fatalf("legacy GetUserByEmail(agent only): %v", err)
	}
	if legacy.GetUser().GetUserId() != agent.GetUser().GetUserId() {
		t.Fatalf("legacy agent-only lookup = %q, want %q", legacy.GetUser().GetUserId(), agent.GetUser().GetUserId())
	}
	if exists, err := NewExistsByEmailLogic(ctx, svcCtx).ExistsByEmail(&userpb.ExistsByEmailRequest{Email: email}); err != nil || !exists.GetExists() {
		t.Fatalf("legacy ExistsByEmail(agent only) = %v, %v; want true", exists.GetExists(), err)
	}
}

func TestSetAccountEmailVerifiedMarksOnlyMatchingKind(t *testing.T) {
	ctx := context.Background()
	store := newFakeStore()
	svcCtx, _ := newAgentAwareSvc(store)

	const email = "verify@example.test"
	human, err := NewCreateUserLogic(ctx, svcCtx).CreateUser(&userpb.CreateUserRequest{Email: email, DisplayName: "Human"})
	if err != nil {
		t.Fatalf("create human: %v", err)
	}
	agent, err := NewCreateUserLogic(ctx, svcCtx).CreateUser(&userpb.CreateUserRequest{Email: email, DisplayName: "Agent", AccountType: "agent"})
	if err != nil {
		t.Fatalf("create agent: %v", err)
	}
	updated, err := NewSetAccountEmailVerifiedLogic(ctx, svcCtx).SetAccountEmailVerified(&userpb.SetAccountEmailVerifiedRequest{
		Email:       email,
		AccountType: "agent",
	})
	if err != nil {
		t.Fatalf("SetAccountEmailVerified: %v", err)
	}
	if updated.GetUser().GetUserId() != agent.GetUser().GetUserId() {
		t.Fatalf("verified account = %q, want agent %q", updated.GetUser().GetUserId(), agent.GetUser().GetUserId())
	}
	if !store.byID[agent.GetUser().GetUserId()].EmailVerifiedAt.Valid {
		t.Fatal("agent email should be verified")
	}
	if store.byID[human.GetUser().GetUserId()].EmailVerifiedAt.Valid {
		t.Fatal("human email must remain untouched")
	}
}
