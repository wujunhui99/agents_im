package gateway

import (
	"context"
	"strings"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/service/mcp-gateway/internal/auth"
	"github.com/wujunhui99/agents_im/service/mcp-gateway/internal/backend"
)

const (
	supportSurfaceIM   = "im"
	supportSurfaceMail = "mail"

	feedbackTitleMaxLen      = 200
	feedbackContentMaxLen    = 10000
	feedbackClientRequestMax = 64
	feedbackProductIM        = "im"
	feedbackProductMail      = "mail"
	feedbackSourceMCP        = "mcp"
	feedbackReporterAgent    = "agent"
	feedbackSubmitToolName   = "submit_feedback"
)

func (s *Server) registerSupportTools() {
	addTool(s, toolSpec{
		Name:  feedbackSubmitToolName,
		Title: "Submit feedback",
		Description: "Report a bug or submit a feature suggestion about Agents IM or Agent Mail to the " +
			"product team. Records a ticket in the product feedback queue (status starts as new); it " +
			"does not send email, open a live chat, or create a GitHub issue. Use when the user asks to " +
			"report a bug or suggestion, or when an agent policy allows reporting a confirmed issue. " +
			"Do not include credentials, access tokens, verification codes, or private mailbox or " +
			"conversation content; never invent reproduction steps. Retrying with the same " +
			"client_request_id returns the original ticket with deduplicated=true. Limit: 20 new " +
			"tickets per Agent per natural day (Asia/Shanghai, UTC+8).",
		// Support is self-service like human feedback: any authenticated Agent
		// token may submit, with no additional OAuth scope.
		Scope:       "",
		InputSchema: submitFeedbackSchema(),
		Idempotent:  true,
		Destructive: false,
		OpenWorld:   false,
	}, s.submitFeedback)
}

func submitFeedbackSchema() map[string]any {
	return objectSchema(map[string]any{
		"category":          enumProperty("feedback category: bug = something broken or incorrect; feature_request = suggestion/improvement; poor_experience = usable but confusing or slow; other = anything else", "bug", "feature_request", "poor_experience", "other"),
		"title":             stringProperty("required concise summary, 1-200 characters"),
		"content":           stringProperty("required details, 1-10000 characters. For bugs include what you tried, what happened, what you expected, and any error code or trace id. For suggestions include the desired behavior and use case."),
		"product":           enumProperty("affected product; default im on the full endpoint and mail on the mail-only endpoint. The mail-only endpoint accepts only mail.", feedbackProductIM, feedbackProductMail),
		"client_request_id": stringProperty("required client-generated idempotency key, 1-64 characters. Retrying with the same value returns the original ticket (deduplicated=true); use a stable value such as <run_id>-<n>."),
	}, "category", "title", "content", "client_request_id")
}

type submitFeedbackInput struct {
	Category        string `json:"category"`
	Title           string `json:"title"`
	Content         string `json:"content"`
	Product         string `json:"product,omitempty"`
	ClientRequestID string `json:"client_request_id"`
}

type submitFeedbackOutput struct {
	FeedbackID   string `json:"feedback_id"`
	Status       string `json:"status"`
	Deduplicated bool   `json:"deduplicated"`
}

func (s *Server) supportSurface() string {
	if s.mailOnly {
		return supportSurfaceMail
	}
	return supportSurfaceIM
}

func (s *Server) submitFeedback(ctx context.Context, in submitFeedbackInput, session auth.Session) (submitFeedbackOutput, error) {
	if s.feedback == nil {
		return submitFeedbackOutput{}, apperror.Internal("feedback backend is not configured")
	}
	category := strings.ToLower(strings.TrimSpace(in.Category))
	switch category {
	case "bug", "feature_request", "poor_experience", "other":
	default:
		return submitFeedbackOutput{}, apperror.InvalidArgumentField("category must be one of bug, feature_request, poor_experience, other", "category")
	}
	title := strings.TrimSpace(in.Title)
	if title == "" {
		return submitFeedbackOutput{}, apperror.InvalidArgumentField("title is required", "title")
	}
	if utf8.RuneCountInString(title) > feedbackTitleMaxLen {
		return submitFeedbackOutput{}, apperror.InvalidArgumentField("title must be at most 200 characters", "title")
	}
	content := strings.TrimSpace(in.Content)
	if content == "" {
		return submitFeedbackOutput{}, apperror.InvalidArgumentField("content is required", "content")
	}
	if utf8.RuneCountInString(content) > feedbackContentMaxLen {
		return submitFeedbackOutput{}, apperror.InvalidArgumentField("content must be at most 10000 characters", "content")
	}
	clientRequestID := strings.TrimSpace(in.ClientRequestID)
	if clientRequestID == "" {
		return submitFeedbackOutput{}, apperror.InvalidArgumentField("client_request_id is required", "client_request_id")
	}
	if utf8.RuneCountInString(clientRequestID) > feedbackClientRequestMax {
		return submitFeedbackOutput{}, apperror.InvalidArgumentField("client_request_id must be at most 64 characters", "client_request_id")
	}
	surface := s.supportSurface()
	product := strings.ToLower(strings.TrimSpace(in.Product))
	if product == "" {
		product = feedbackProductIM
		if surface == supportSurfaceMail {
			product = feedbackProductMail
		}
	}
	if product != feedbackProductIM && product != feedbackProductMail {
		return submitFeedbackOutput{}, apperror.InvalidArgumentField("product must be im or mail", "product")
	}
	if surface == supportSurfaceMail && product != feedbackProductMail {
		return submitFeedbackOutput{}, apperror.InvalidArgumentField("mail-only endpoint accepts only product=mail", "product")
	}
	meta := map[string]any{
		"source":        feedbackSourceMCP,
		"surface":       surface,
		"product":       product,
		"reporter_type": feedbackReporterAgent,
		"tool":          feedbackSubmitToolName,
	}
	if clientID := strings.TrimSpace(session.ClientID); clientID != "" {
		meta["oauth_client_id"] = clientID
	}
	if version := protocolVersionFromContext(ctx); version != "" {
		meta["mcp_protocol_version"] = version
	}
	if traceID := responseTraceID(ctx); traceID != "" {
		meta["trace_id"] = traceID
	}
	result, err := s.feedback.CreateFeedback(ctx, backend.CreateFeedbackInput{
		UserID:          session.Subject(),
		Category:        category,
		Title:           title,
		Content:         content,
		ClientRequestID: clientRequestID,
		ClientMeta:      meta,
	})
	if err != nil {
		return submitFeedbackOutput{}, err
	}
	return submitFeedbackOutput{
		FeedbackID:   result.FeedbackID,
		Status:       result.Status,
		Deduplicated: result.Deduplicated,
	}, nil
}

type mcpProtocolVersionKey struct{}

func contextWithMCPProtocolVersion(ctx context.Context, req *mcp.CallToolRequest) context.Context {
	if req == nil || req.Params == nil {
		return ctx
	}
	version := ""
	if raw, ok := req.Params.GetMeta()[mcp.MetaKeyProtocolVersion].(string); ok {
		version = strings.TrimSpace(raw)
	}
	if version == "" && req.Extra != nil && req.Extra.Header != nil {
		version = strings.TrimSpace(req.Extra.Header.Get("Mcp-Protocol-Version"))
	}
	if version == "" {
		return ctx
	}
	return context.WithValue(ctx, mcpProtocolVersionKey{}, version)
}

func protocolVersionFromContext(ctx context.Context) string {
	version, _ := ctx.Value(mcpProtocolVersionKey{}).(string)
	return version
}
