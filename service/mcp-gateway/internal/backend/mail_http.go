package backend

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/wujunhui99/agents_im/pkg/apperror"
)

// MailHTTPBackend is the adapter from the MCP gateway's MailBackend port to the
// internal HTTP API of service/mailbox. The mailbox service owns all mail
// state and rules; this adapter only transports the authenticated agent id.
type MailHTTPBackend struct {
	baseURL string
	token   string
	client  *http.Client
}

// NewMailHTTPBackend builds an internal mailbox client. The token is sent only
// to the configured cluster-internal base URL.
func NewMailHTTPBackend(baseURL, token string, timeout time.Duration) *MailHTTPBackend {
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	return &MailHTTPBackend{
		baseURL: strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		token:   strings.TrimSpace(token),
		client:  &http.Client{Timeout: timeout},
	}
}

func (b *MailHTTPBackend) ClaimMailbox(ctx context.Context, agentID, prefix string) (*Mailbox, error) {
	var response struct {
		Mailbox Mailbox `json:"mailbox"`
	}
	err := b.do(ctx, http.MethodPost, "/internal/mailboxes/claim", nil, agentID, map[string]string{"prefix": prefix}, &response)
	if err != nil {
		return nil, err
	}
	return &response.Mailbox, nil
}

func (b *MailHTTPBackend) GetMailbox(ctx context.Context, agentID string) (*Mailbox, error) {
	var response struct {
		Mailbox Mailbox `json:"mailbox"`
	}
	if err := b.do(ctx, http.MethodGet, "/internal/mailbox", nil, agentID, nil, &response); err != nil {
		return nil, err
	}
	return &response.Mailbox, nil
}

func (b *MailHTTPBackend) ListInbox(ctx context.Context, agentID string, limit int, cursor string, unreadOnly bool) (*MailInboxPage, error) {
	query := url.Values{}
	query.Set("limit", strconv.Itoa(limit))
	if cursor != "" {
		query.Set("cursor", cursor)
	}
	if unreadOnly {
		query.Set("unread_only", "true")
	}
	var page MailInboxPage
	if err := b.do(ctx, http.MethodGet, "/internal/inbox", query, agentID, nil, &page); err != nil {
		return nil, err
	}
	if page.Messages == nil {
		page.Messages = []MailSummary{}
	}
	for i := range page.Messages {
		if page.Messages[i].To == nil {
			page.Messages[i].To = []string{}
		}
	}
	return &page, nil
}

func (b *MailHTTPBackend) ReadEmail(ctx context.Context, agentID, messageID string) (*MailMessage, error) {
	var response struct {
		Message MailMessage `json:"message"`
	}
	path := "/internal/messages/" + url.PathEscape(messageID)
	if err := b.do(ctx, http.MethodGet, path, nil, agentID, nil, &response); err != nil {
		return nil, err
	}
	if response.Message.To == nil {
		response.Message.To = []string{}
	}
	if response.Message.CC == nil {
		response.Message.CC = []string{}
	}
	if response.Message.Attachments == nil {
		response.Message.Attachments = []MailAttachment{}
	}
	return &response.Message, nil
}

func (b *MailHTTPBackend) do(ctx context.Context, method, path string, query url.Values, agentID string, input, output any) error {
	if b.baseURL == "" {
		return apperror.Internal("mailbox backend is not configured")
	}
	endpoint := b.baseURL + path
	if len(query) > 0 {
		endpoint += "?" + query.Encode()
	}

	var body io.Reader
	if input != nil {
		encoded, err := json.Marshal(input)
		if err != nil {
			return apperror.Internal("failed to encode mailbox request")
		}
		body = bytes.NewReader(encoded)
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		return apperror.Internal("failed to build mailbox request")
	}
	req.Header.Set("Accept", "application/json")
	if input != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if b.token != "" {
		req.Header.Set("Authorization", "Bearer "+b.token)
	}
	if agentID != "" {
		req.Header.Set("X-Agent-ID", agentID)
	}

	resp, err := b.client.Do(req)
	if err != nil {
		return apperror.ServiceUnavailable("mailbox service unavailable")
	}
	defer resp.Body.Close()

	// The internal API returns only one message plus a bounded attachment list;
	// 8 MiB leaves generous headroom for the largest allowed body.
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return apperror.ServiceUnavailable("mailbox service returned an unreadable response")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return mailboxHTTPError(resp.StatusCode, raw)
	}
	if output == nil {
		return nil
	}
	if err := json.Unmarshal(raw, output); err != nil {
		return apperror.Internal("mailbox service returned an invalid response")
	}
	return nil
}

func mailboxHTTPError(status int, raw []byte) error {
	var envelope struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
			Field   string `json:"field"`
		} `json:"error"`
	}
	_ = json.Unmarshal(raw, &envelope)
	message := strings.TrimSpace(envelope.Error.Message)
	if message == "" {
		switch status {
		case http.StatusBadRequest:
			message = "invalid mailbox request"
		case http.StatusUnauthorized:
			message = "mailbox authentication failed"
		case http.StatusNotFound:
			message = "mailbox resource not found"
		case http.StatusConflict:
			message = "mailbox conflict"
		case http.StatusServiceUnavailable:
			message = "mailbox service unavailable"
		default:
			message = "mailbox service error"
		}
	}

	// Only map the closed set the mailbox API contract uses. Unknown codes are
	// not forwarded blindly to MCP clients.
	var code apperror.Code
	switch status {
	case http.StatusBadRequest:
		code = apperror.CodeInvalidArgument
	case http.StatusUnauthorized:
		code = apperror.CodeUnauthenticated
	case http.StatusNotFound:
		code = apperror.CodeNotFound
	case http.StatusConflict:
		code = apperror.CodeAlreadyExists
	case http.StatusServiceUnavailable:
		code = apperror.CodeServiceUnavailable
	default:
		code = apperror.CodeInternal
	}
	switch envelope.Error.Code {
	case string(apperror.CodeInvalidArgument), string(apperror.CodeUnauthenticated),
		string(apperror.CodeForbidden), string(apperror.CodeNotFound),
		string(apperror.CodeAlreadyExists), string(apperror.CodeRateLimited),
		string(apperror.CodeServiceUnavailable), string(apperror.CodeInternal):
		code = apperror.Code(envelope.Error.Code)
	}
	appErr := apperror.New(code, message)
	if strings.TrimSpace(envelope.Error.Field) != "" {
		appErr.WithField(strings.TrimSpace(envelope.Error.Field))
	}
	return appErr
}
