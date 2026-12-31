// Package httpapi assembles the messages domain's own HTTP API.
//
// The edge api-gateway is the only public ingress: it authenticates/authorizes
// and proxies here after injecting trusted X-Agents-* identity headers. This
// server exposes only the static routes embedded in routes.yaml.
package httpapi

import (
	_ "embed"
	"net/http"

	"github.com/wujunhui99/agents_im/pkg/domainhttp"
	"github.com/wujunhui99/agents_im/pkg/health"
	msghandler "github.com/wujunhui99/agents_im/service/messages/internal/http/msg/handler/msg"
	msgsvc "github.com/wujunhui99/agents_im/service/messages/internal/http/msg/svc"
)

// routesYAML is the messages domain route table.
//
//go:embed routes.yaml
var routesYAML []byte

// NewHandler compiles the embedded route table and registers every messages
// HTTP handler through pkg/domainhttp.
func NewHandler(svcCtx *msgsvc.ServiceContext) (http.Handler, error) {
	handlers := map[string]http.HandlerFunc{
		"healthz": health.LivenessHandler("messages"),

		"msg.send_message":                    msghandler.SendMessageHandler(svcCtx),
		"msg.pull_messages":                   msghandler.PullMessagesHandler(svcCtx),
		"msg.get_conversation_seqs":           msghandler.GetConversationSeqsHandler(svcCtx),
		"msg.mark_conversation_as_read":       msghandler.MarkConversationAsReadHandler(svcCtx),
		"msg.create_feedback":                 msghandler.CreateFeedbackHandler(svcCtx),
		"msg.get_paired_agent":                msghandler.PairedAgentHandler(svcCtx),
		"msg.agent_get_conversation_seqs":     msghandler.AgentGetConversationSeqsHandler(svcCtx),
		"msg.agent_pull_messages":             msghandler.AgentPullMessagesHandler(svcCtx),
		"msg.agent_send_message":              msghandler.AgentSendMessageHandler(svcCtx),
		"msg.agent_mark_conversation_as_read": msghandler.AgentMarkConversationAsReadHandler(svcCtx),
	}
	return domainhttp.NewHandler("messages", routesYAML, handlers)
}
