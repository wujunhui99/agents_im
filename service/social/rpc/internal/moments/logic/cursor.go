package logic

import (
	"encoding/base64"
	"strconv"
	"strings"
	"time"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	momentmodel "github.com/wujunhui99/agents_im/service/social/rpc/internal/moments/model"
)

// 动态流 keyset 游标编码：base64url("<created_at RFC3339Nano>|<id>")。
// 用 (created_at, id) 做严格小于翻页，避免 offset 在并发发布时重复/漏条。
func encodeFeedCursor(row *momentmodel.Moment) string {
	if row == nil {
		return ""
	}
	raw := row.CreatedAt.UTC().Format(feedCursorTimeLayout) + feedCursorSep + strconv.FormatInt(row.Id, 10)
	return base64.RawURLEncoding.EncodeToString([]byte(raw))
}

// decodeFeedCursor 解析 next_cursor；空串返回 nil（第一页）。畸形游标 → InvalidArgument。
func decodeFeedCursor(cursor string) (*momentmodel.FeedCursor, error) {
	trimmed := strings.TrimSpace(cursor)
	if trimmed == "" {
		return nil, nil
	}
	decoded, err := base64.RawURLEncoding.DecodeString(trimmed)
	if err != nil {
		return nil, apperror.InvalidArgumentField("cursor is invalid", "cursor")
	}
	parts := strings.SplitN(string(decoded), feedCursorSep, 2)
	if len(parts) != 2 {
		return nil, apperror.InvalidArgumentField("cursor is invalid", "cursor")
	}
	createdAt, err := time.Parse(feedCursorTimeLayout, parts[0])
	if err != nil {
		return nil, apperror.InvalidArgumentField("cursor is invalid", "cursor")
	}
	id, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil || id <= 0 {
		return nil, apperror.InvalidArgumentField("cursor is invalid", "cursor")
	}
	return &momentmodel.FeedCursor{CreatedAt: createdAt.UTC(), Id: id}, nil
}
