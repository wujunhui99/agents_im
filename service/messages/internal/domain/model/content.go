package model

import (
	"encoding/json"
	"strconv"
	"strings"

	domainerrors "github.com/wujunhui99/agents_im/service/messages/internal/domain/errors"
)

// ContentType is the message body kind exposed on the wire.
type ContentType string

const (
	ContentTypeText  ContentType = "text"
	ContentTypeImage ContentType = "image"
	ContentTypeFile  ContentType = "file"
	// ContentTypeAt is an @-mention message (OpenIM AtText): content is JSON
	// {"text":..,"atUserList":[..],..}. The at-user list drives group-chat agent
	// wakeups (only @-ed agents run).
	ContentTypeAt ContentType = "at"
)

const (
	contentTypeTextValue  int64 = 1
	contentTypeImageValue int64 = 2
	contentTypeFileValue  int64 = 3
	// contentTypeAtValue mirrors OpenIM's AtText content type code (106).
	contentTypeAtValue int64 = 106
)

const (
	maxTextRunes       = 4096
	maxStructuredRunes = 8192
	maxAtUserCount     = 50
	maxAtUserIDRunes   = 128
	maxAtTextRunes     = 4096
)

// ParseContentType normalises the wire content type.
func ParseContentType(raw string) (ContentType, error) {
	switch ContentType(strings.ToLower(strings.TrimSpace(raw))) {
	case ContentTypeText:
		return ContentTypeText, nil
	case ContentTypeImage:
		return ContentTypeImage, nil
	case ContentTypeFile:
		return ContentTypeFile, nil
	case ContentTypeAt:
		return ContentTypeAt, nil
	default:
		return "", domainerrors.InvalidArgument("content_type must be text, image, file, or at")
	}
}

// Value maps the content type to its persisted smallint code.
func (t ContentType) Value() (int64, error) {
	switch t {
	case ContentTypeText:
		return contentTypeTextValue, nil
	case ContentTypeImage:
		return contentTypeImageValue, nil
	case ContentTypeFile:
		return contentTypeFileValue, nil
	case ContentTypeAt:
		return contentTypeAtValue, nil
	default:
		return 0, domainerrors.InvalidArgument("content_type must be text, image, file, or at")
	}
}

func (t ContentType) String() string { return string(t) }

// RequiresMediaValidation reports whether the content references a media
// object that the resource context must authorise before the message is stored.
func (t ContentType) RequiresMediaValidation() bool {
	return t == ContentTypeImage || t == ContentTypeFile
}

// ContentTypeFromValue maps a persisted smallint back to the wire kind. Unknown
// codes are rendered as their decimal string, exactly like the legacy model did.
func ContentTypeFromValue(value int64) ContentType {
	switch value {
	case contentTypeTextValue:
		return ContentTypeText
	case contentTypeImageValue:
		return ContentTypeImage
	case contentTypeFileValue:
		return ContentTypeFile
	case contentTypeAtValue:
		return ContentTypeAt
	default:
		return ContentType(strconv.FormatInt(value, 10))
	}
}

// Content is a message body value object: the wire content plus its kind, with
// the storage encoding ("text" is wrapped as {"text":...}, structured bodies are
// kept as JSON) owned here instead of in a model package.
type Content struct {
	contentType ContentType
	raw         string
}

// NewContent normalises and validates an inbound content body.
func NewContent(rawType, rawContent string) (Content, error) {
	contentType, err := ParseContentType(rawType)
	if err != nil {
		return Content{}, err
	}
	content := strings.TrimSpace(rawContent)
	if content == "" {
		return Content{}, domainerrors.InvalidArgument("content is required")
	}
	switch contentType {
	case ContentTypeText:
		if len([]rune(content)) > maxTextRunes {
			return Content{}, domainerrors.InvalidArgument("content must be 4096 characters or fewer")
		}
	case ContentTypeImage, ContentTypeFile:
		if len([]rune(content)) > maxStructuredRunes {
			return Content{}, domainerrors.InvalidArgument("content must be 8192 characters or fewer")
		}
		if !json.Valid([]byte(content)) {
			return Content{}, domainerrors.InvalidArgument("content must be valid JSON for image/file messages")
		}
	case ContentTypeAt:
		if len([]rune(content)) > maxStructuredRunes {
			return Content{}, domainerrors.InvalidArgument("content must be 8192 characters or fewer")
		}
		if _, err := parseAtContent(content); err != nil {
			return Content{}, err
		}
	}
	return Content{contentType: contentType, raw: content}, nil
}

// StoredContent rebuilds a content value from a persisted row without
// re-validating it (storage is the source of truth for old rows).
func StoredContent(rawType ContentType, raw string) Content {
	return Content{contentType: rawType, raw: raw}
}

func (c Content) Type() ContentType { return c.contentType }

func (c Content) Raw() string { return c.raw }

func (c Content) IsZero() bool { return c.contentType == "" && c.raw == "" }

// Encode produces the JSONB value persisted in messages.content.
func (c Content) Encode() (string, error) {
	if c.contentType == ContentTypeText {
		encoded, err := json.Marshal(struct {
			Text string `json:"text"`
		}{Text: c.raw})
		if err != nil {
			return "", domainerrors.InternalWithCause(err)
		}
		return string(encoded), nil
	}
	if !json.Valid([]byte(c.raw)) {
		return "", domainerrors.InvalidArgument("content must be valid JSON")
	}
	return c.raw, nil
}

// ClientValue decodes a persisted body back to the wire content string: text is
// unwrapped from {"text":...}, every structured body (image/file/at) is passed
// through verbatim so atUserList survives for rendering.
func (c Content) ClientValue() string {
	if c.contentType != ContentTypeText {
		return c.raw
	}
	var textBody struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal([]byte(c.raw), &textBody); err == nil && textBody.Text != "" {
		return textBody.Text
	}
	return c.raw
}

// MediaID returns the media object referenced by an image/file body (empty for
// every other content type or a malformed body).
func (c Content) MediaID() string {
	if c.contentType != ContentTypeImage && c.contentType != ContentTypeFile {
		return ""
	}
	var payload struct {
		MediaID    string `json:"mediaId"`
		MediaIDAlt string `json:"media_id"`
	}
	if err := json.Unmarshal([]byte(c.raw), &payload); err != nil {
		return ""
	}
	if payload.MediaID != "" {
		return payload.MediaID
	}
	return payload.MediaIDAlt
}

// AtUserIDs returns the @-mentioned account ids of an `at` body (deduplicated,
// trimmed). It is empty for any other content type.
func (c Content) AtUserIDs() []string {
	if c.contentType != ContentTypeAt {
		return nil
	}
	ids, err := parseAtContent(c.raw)
	if err != nil {
		return nil
	}
	return ids
}

// atMessageContent is the inbound `at` body (OpenIM AtText semantics): the real
// mention set is atUserList; text is display-only. atUsersInfo/isAtSelf are
// carried by the client and passed through unvalidated.
type atMessageContent struct {
	Text       string   `json:"text"`
	AtUserList []string `json:"atUserList"`
}

// parseAtContent validates and parses an `at` body.
func parseAtContent(content string) ([]string, error) {
	if !json.Valid([]byte(content)) {
		return nil, domainerrors.InvalidArgument("content must be valid JSON for at messages")
	}
	var parsed atMessageContent
	if err := json.Unmarshal([]byte(content), &parsed); err != nil {
		return nil, domainerrors.InvalidArgument("content must be valid JSON for at messages")
	}
	text := strings.TrimSpace(parsed.Text)
	if text == "" {
		return nil, domainerrors.InvalidArgument("at message text is required")
	}
	if len([]rune(text)) > maxAtTextRunes {
		return nil, domainerrors.InvalidArgument("at message text must be 4096 characters or fewer")
	}
	ids := make([]string, 0, len(parsed.AtUserList))
	seen := make(map[string]struct{}, len(parsed.AtUserList))
	for _, raw := range parsed.AtUserList {
		id := strings.TrimSpace(raw)
		if id == "" {
			continue
		}
		if len([]rune(id)) > maxAtUserIDRunes {
			return nil, domainerrors.InvalidArgument("atUserList entry must be 128 characters or fewer")
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		return nil, domainerrors.InvalidArgument("atUserList must contain at least one user id")
	}
	if len(ids) > maxAtUserCount {
		return nil, domainerrors.InvalidArgument("atUserList must contain 50 user ids or fewer")
	}
	return ids, nil
}
