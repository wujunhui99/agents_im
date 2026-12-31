package msg

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/wujunhui99/agents_im/pkg/ctxuser"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/msg/svc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type pairedAgentTestData struct {
	Agent *struct {
		AgentID     string `json:"agent_id"`
		Email       string `json:"email"`
		DisplayName string `json:"display_name"`
	} `json:"agent"`
}

func TestPairedAgentHandlerReturnsSameEmailPairedAgent(t *testing.T) {
	env := newAgentChatEnv()
	handler := PairedAgentHandler(env.svc)
	recorder := performAgentChat(
		handler,
		agentChatHumanRequest(http.MethodGet, "/me/paired-agent", "", nil),
	)

	envelope := requireAgentChatOK(t, recorder)
	var data pairedAgentTestData
	if err := json.Unmarshal(envelope.Data, &data); err != nil {
		t.Fatalf("decode paired agent data: %v; data=%s", err, string(envelope.Data))
	}
	if data.Agent == nil {
		t.Fatalf("paired agent = nil, want agent; body=%s", recorder.Body.String())
	}
	if data.Agent.AgentID != agentChatAgentPublicID {
		t.Fatalf("agent_id = %q, want %q", data.Agent.AgentID, agentChatAgentPublicID)
	}
	if data.Agent.Email != agentChatEmail || data.Agent.DisplayName != "Alice Agent" {
		t.Fatalf("agent = %+v, want email=%q display_name=Alice Agent", data.Agent, agentChatEmail)
	}
	if len(env.users.calls) != 1 || env.users.calls[0] != agentChatHumanInternalID {
		t.Fatalf("user lookups = %v, want authenticated human only", env.users.calls)
	}
	if len(env.accounts.calls) != 1 {
		t.Fatalf("account lookups = %d, want 1", len(env.accounts.calls))
	}
	if got := env.accounts.calls[0].GetEmail(); got != agentChatEmail {
		t.Fatalf("lookup email = %q, want %q", got, agentChatEmail)
	}
	if got := env.accounts.calls[0].GetAccountType(); got != ctxuser.AccountTypeAgent {
		t.Fatalf("lookup account type = %q, want %q", got, ctxuser.AccountTypeAgent)
	}
}

func TestPairedAgentHandlerReturnsNullWhenUnpaired(t *testing.T) {
	for name, prepare := range map[string]func(env *agentChatEnv){
		"empty lookup response": func(env *agentChatEnv) { env.accounts.agent = nil },
		"not found": func(env *agentChatEnv) {
			env.accounts.err = status.Error(codes.NotFound, "no same-email agent")
		},
	} {
		t.Run(name, func(t *testing.T) {
			env := newAgentChatEnv()
			prepare(env)
			recorder := performAgentChat(
				PairedAgentHandler(env.svc),
				agentChatHumanRequest(http.MethodGet, "/me/paired-agent", "", nil),
			)

			envelope := requireAgentChatOK(t, recorder)
			var data pairedAgentTestData
			if err := json.Unmarshal(envelope.Data, &data); err != nil {
				t.Fatalf("decode paired agent data: %v; data=%s", err, string(envelope.Data))
			}
			if data.Agent != nil {
				t.Fatalf("paired agent = %+v, want null", data.Agent)
			}
			if string(envelope.Data) != `{"agent":null}` {
				t.Fatalf("data = %s, want {\"agent\":null}", string(envelope.Data))
			}
			if len(env.accounts.calls) != 1 {
				t.Fatalf("account lookups = %d, want 1", len(env.accounts.calls))
			}
		})
	}
}

func TestPairedAgentHandlerRejectsAgentTokens(t *testing.T) {
	env := newAgentChatEnv()
	recorder := performAgentChat(
		PairedAgentHandler(env.svc),
		agentChatAgentTokenRequest(http.MethodGet, "/me/paired-agent", "", nil),
	)

	requireAgentChatError(t, recorder, http.StatusForbidden, "FORBIDDEN")
	if len(env.users.calls) != 0 || len(env.accounts.calls) != 0 {
		t.Fatalf("agent token reached identity: users=%v accounts=%d", env.users.calls, len(env.accounts.calls))
	}
}

func TestPairedAgentHandlerFailsVisiblyWhenIdentityIsUnavailable(t *testing.T) {
	env := newAgentChatEnv()
	env.svc = &svc.ServiceContext{}
	recorder := performAgentChat(
		PairedAgentHandler(env.svc),
		agentChatHumanRequest(http.MethodGet, "/me/paired-agent", "", nil),
	)

	requireAgentChatError(t, recorder, http.StatusServiceUnavailable, "SERVICE_UNAVAILABLE")
}
