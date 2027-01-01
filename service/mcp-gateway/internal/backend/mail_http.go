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

// MailHTTPBackend is the adapter from the gateway's MailBackend port to the
// internal HTTP API of service/mailbox. The mailbox service owns all mail
// state and rules; this adapter only transports the authenticated subject id
// (an agt_ Agent id or a hum_ human mail-token subject; the mailbox service
// resolves it to the human owner internally) and the optional mailbox id.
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

func (b *MailHTTPBackend) ClaimMailbox(ctx context.Context, agentID string, in ClaimMailboxInput) (*ClaimMailboxResult, error) {
	body := map[string]string{"prefix": in.Prefix}
	if in.Domain != "" {
		body["domain"] = in.Domain
	}
	var response ClaimMailboxResult
	if err := b.do(ctx, http.MethodPost, "/internal/mailboxes/claim", nil, agentID, body, &response); err != nil {
		return nil, err
	}
	response.Quota = normalizeMailQuota(response.Quota)
	return &response, nil
}

func (b *MailHTTPBackend) ListDomains(ctx context.Context, agentID string) (*MailDomains, error) {
	var response MailDomains
	if err := b.do(ctx, http.MethodGet, "/internal/domains", nil, agentID, nil, &response); err != nil {
		return nil, err
	}
	if response.Domains == nil {
		response.Domains = []string{}
	}
	return &response, nil
}

func (b *MailHTTPBackend) GetMailbox(ctx context.Context, agentID, mailboxID string) (*Mailbox, error) {
	if strings.TrimSpace(mailboxID) != "" {
		// The internal API exposes one primary mailbox and the full list, not a
		// by-id lookup. Selecting from the agent-scoped list keeps ownership
		// enforcement in the mailbox service and returns 404 when the id is
		// unknown or belongs to another agent.
		list, err := b.ListMailboxes(ctx, agentID)
		if err != nil {
			return nil, err
		}
		for i := range list.Mailboxes {
			if list.Mailboxes[i].ID == mailboxID {
				mailbox := list.Mailboxes[i]
				return &mailbox, nil
			}
		}
		return nil, apperror.NotFound("mailbox not found").WithField("mailbox_id")
	}
	var response struct {
		Mailbox Mailbox   `json:"mailbox"`
		Quota   MailQuota `json:"quota"`
	}
	if err := b.do(ctx, http.MethodGet, "/internal/mailbox", nil, agentID, nil, &response); err != nil {
		return nil, err
	}
	return &response.Mailbox, nil
}

func (b *MailHTTPBackend) ListMailboxes(ctx context.Context, agentID string) (*MailboxList, error) {
	var response MailboxList
	if err := b.do(ctx, http.MethodGet, "/internal/mailboxes", nil, agentID, nil, &response); err != nil {
		return nil, err
	}
	if response.Mailboxes == nil {
		response.Mailboxes = []Mailbox{}
	}
	response.Quota = normalizeMailQuota(response.Quota)
	return &response, nil
}

func (b *MailHTTPBackend) GetQuota(ctx context.Context, agentID string) (*MailQuota, error) {
	var response struct {
		Quota MailQuota `json:"quota"`
	}
	if err := b.do(ctx, http.MethodGet, "/internal/quota", nil, agentID, nil, &response); err != nil {
		return nil, err
	}
	quota := normalizeMailQuota(response.Quota)
	return &quota, nil
}

func (b *MailHTTPBackend) ListInbox(ctx context.Context, agentID, mailboxID string, limit int, cursor string, unreadOnly bool) (*MailInboxPage, error) {
	query := url.Values{}
	if mailboxID != "" {
		query.Set("mailbox_id", mailboxID)
	}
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

func (b *MailHTTPBackend) ReadEmail(ctx context.Context, agentID, mailboxID, messageID string) (*MailMessage, error) {
	query := url.Values{}
	if mailboxID != "" {
		query.Set("mailbox_id", mailboxID)
	}
	var response struct {
		Message MailMessage `json:"message"`
	}
	path := "/internal/messages/" + url.PathEscape(messageID)
	if err := b.do(ctx, http.MethodGet, path, query, agentID, nil, &response); err != nil {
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

func (b *MailHTTPBackend) AssignMailboxOrganization(ctx context.Context, agentID, mailboxID, orgID string) (*Mailbox, error) {
	path := "/internal/mailboxes/" + url.PathEscape(mailboxID) + "/organization"
	var response struct {
		Mailbox Mailbox `json:"mailbox"`
	}
	if err := b.do(ctx, http.MethodPut, path, nil, agentID, map[string]string{"org_id": orgID}, &response); err != nil {
		return nil, err
	}
	return &response.Mailbox, nil
}

func (b *MailHTTPBackend) RemoveMailboxOrganization(ctx context.Context, agentID, mailboxID string) (*Mailbox, error) {
	path := "/internal/mailboxes/" + url.PathEscape(mailboxID) + "/organization"
	var response struct {
		Mailbox Mailbox `json:"mailbox"`
	}
	if err := b.do(ctx, http.MethodDelete, path, nil, agentID, nil, &response); err != nil {
		return nil, err
	}
	return &response.Mailbox, nil
}

func (b *MailHTTPBackend) ListOrganizationMailboxes(ctx context.Context, orgID string) ([]Mailbox, error) {
	var response struct {
		Mailboxes []Mailbox `json:"mailboxes"`
	}
	path := "/internal/organizations/" + url.PathEscape(orgID) + "/mailboxes"
	if err := b.do(ctx, http.MethodGet, path, nil, "", nil, &response); err != nil {
		return nil, err
	}
	if response.Mailboxes == nil {
		response.Mailboxes = []Mailbox{}
	}
	return response.Mailboxes, nil
}

func (b *MailHTTPBackend) ListOrganizationInbox(ctx context.Context, orgID, mailboxID string, limit int, cursor string, unreadOnly bool) (*MailInboxPage, error) {
	query := url.Values{}
	query.Set("limit", strconv.Itoa(limit))
	if cursor != "" {
		query.Set("cursor", cursor)
	}
	if unreadOnly {
		query.Set("unread_only", "true")
	}
	path := "/internal/organizations/" + url.PathEscape(orgID) + "/mailboxes/" + url.PathEscape(mailboxID) + "/messages"
	var page MailInboxPage
	if err := b.do(ctx, http.MethodGet, path, query, "", nil, &page); err != nil {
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

func (b *MailHTTPBackend) ReadOrganizationEmail(ctx context.Context, orgID, mailboxID, messageID string) (*MailMessage, error) {
	path := "/internal/organizations/" + url.PathEscape(orgID) + "/mailboxes/" + url.PathEscape(mailboxID) + "/messages/" + url.PathEscape(messageID)
	var response struct {
		Message MailMessage `json:"message"`
	}
	if err := b.do(ctx, http.MethodGet, path, nil, "", nil, &response); err != nil {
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

func normalizeMailQuota(quota MailQuota) MailQuota {
	if quota.Grants == nil {
		quota.Grants = []MailGrant{}
	}
	return quota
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
		req.Header.Set("X-Mail-Owner-ID", agentID)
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
	quotaExceeded := strings.EqualFold(strings.TrimSpace(envelope.Error.Code), string(CodeQuotaExceeded))
	if message == "" {
		switch {
		case quotaExceeded:
			message = "mailbox quota exceeded"
		case status == http.StatusBadRequest:
			message = "invalid mailbox request"
		case status == http.StatusUnauthorized:
			message = "mailbox authentication failed"
		case status == http.StatusNotFound:
			message = "mailbox resource not found"
		case status == http.StatusConflict:
			message = "mailbox conflict"
		case status == http.StatusServiceUnavailable:
			message = "mailbox service unavailable"
		default:
			message = "mailbox service error"
		}
	}

	// Only map the closed set the mailbox API contract uses. Unknown codes are
	// not forwarded blindly to MCP clients (QUOTA_EXCEEDED is the one extra
	// domain code the mailbox service emits).
	var code apperror.Code
	if quotaExceeded {
		code = CodeQuotaExceeded
	} else {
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
	}
	appErr := apperror.New(code, message)
	if field := strings.TrimSpace(envelope.Error.Field); field != "" {
		appErr.WithField(field)
	}
	return appErr
}
