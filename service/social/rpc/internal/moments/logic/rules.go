package logic

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/service/social/rpc/internal/friends/model"
	momentmodel "github.com/wujunhui99/agents_im/service/social/rpc/internal/moments/model"
	"github.com/wujunhui99/agents_im/service/social/rpc/internal/moments/svc"
)

// 「朋友动态」业务规则：可见范围、内容校验、好友集合与 public_id 解析。
// 所有权限判定都在这一层（后端强制），BFF 只做资料/图片 URL 的聚合，不重复判定。

const (
	visibilityPublic  = "public"
	visibilityFriends = "friends"
	visibilityPrivate = "private"

	maxContentRunes = 2000
	maxCommentRunes = 500
	maxMediaPerPost = 9

	defaultFeedLimit       = 20
	maxFeedLimit           = 50
	maxCommentsPerMoment   = 50
	feedCursorTimeLayout   = time.RFC3339Nano
	feedCursorSep          = "|"
	errMomentNotFound      = "moment not found"
	errCommentEmpty        = "comment content is required"
	errCommentTooLong      = "comment content must be 500 characters or fewer"
	errContentTooLong      = "content must be 2000 characters or fewer"
	errMomentEmpty         = "content or images are required"
	errTooManyMedia        = "a moment can contain at most 9 images"
	errVisibilityInvalid   = "visibility must be public, friends, or private"
	errViewerRequired      = "viewer_id is required"
	errMomentIDRequired    = "moment_id is required"
	errFriendLookupFailed  = "load friend relationships"
	errMediaResolveFailed  = "resolve moment media"
	errMomentLoadFailed    = "load moment failed"
	errMomentWriteFailed   = "write moment failed"
	errLikeWriteFailed     = "write moment like failed"
	errCommentWriteFailed  = "write moment comment failed"
	errPublicIDLookupFails = "resolve public ids"
)

// visibilityToString 把 DB 整型映射为对外字符串；未知值按 friends 处理（最小可见，
// 避免历史脏数据被误当成 public 泄漏）。
func visibilityToString(visibility int64) string {
	switch visibility {
	case momentmodel.VisibilityPublic:
		return visibilityPublic
	case momentmodel.VisibilityPrivate:
		return visibilityPrivate
	default:
		return visibilityFriends
	}
}

// visibilityFromString 校验并映射对外字符串；空值取默认 friends（与建表默认一致）。
func visibilityFromString(value string) (int64, error) {
	switch strings.TrimSpace(value) {
	case "":
		return momentmodel.VisibilityFriends, nil
	case visibilityPublic:
		return momentmodel.VisibilityPublic, nil
	case visibilityFriends:
		return momentmodel.VisibilityFriends, nil
	case visibilityPrivate:
		return momentmodel.VisibilityPrivate, nil
	default:
		return 0, apperror.InvalidArgumentField(errVisibilityInvalid, "visibility")
	}
}

// normalizeMomentContent 校验并归一化动态正文：去首尾空白，0..2000 字。
func normalizeMomentContent(content string) (string, error) {
	trimmed := strings.TrimSpace(content)
	if utf8.RuneCountInString(trimmed) > maxContentRunes {
		return "", apperror.InvalidArgumentField(errContentTooLong, "content")
	}
	return trimmed, nil
}

// normalizeCommentContent 校验并归一化评论：去首尾空白，1..500 字。
func normalizeCommentContent(content string) (string, error) {
	trimmed := strings.TrimSpace(content)
	if trimmed == "" {
		return "", apperror.InvalidArgumentField(errCommentEmpty, "content")
	}
	if utf8.RuneCountInString(trimmed) > maxCommentRunes {
		return "", apperror.InvalidArgumentField(errCommentTooLong, "content")
	}
	return trimmed, nil
}

// validateCreateMoment 校验发布入参并返回归一化后的 content/visibility。
// 纯图片动态允许 content 为空，但正文与图片不能同时为空。
func validateCreateMoment(content, visibility string, mediaIDs []string) (string, int64, error) {
	normalized, err := normalizeMomentContent(content)
	if err != nil {
		return "", 0, err
	}
	if len(mediaIDs) > maxMediaPerPost {
		return "", 0, apperror.InvalidArgumentField(errTooManyMedia, "media_ids")
	}
	if normalized == "" && len(mediaIDs) == 0 {
		return "", 0, apperror.InvalidArgument(errMomentEmpty)
	}
	visibilityValue, err := visibilityFromString(visibility)
	if err != nil {
		return "", 0, err
	}
	return normalized, visibilityValue, nil
}

// viewerID 校验并返回请求者内部 account_id。
func viewerID(id string) (string, error) {
	trimmed := strings.TrimSpace(id)
	if trimmed == "" {
		return "", apperror.Unauthenticated("viewer_id is required")
	}
	return trimmed, nil
}

// friendIDs 返回 viewer 的 accepted 好友内部 id 集合（去重）。friendships 是
// 双向写入的单向行，这里两个方向都读，兼容历史不对称数据。
func friendIDs(ctx context.Context, svcCtx *svc.ServiceContext, accountID string) ([]string, error) {
	if svcCtx == nil || svcCtx.FriendshipModel == nil {
		return nil, nil
	}
	forward, err := svcCtx.FriendshipModel.ListByAccountStatus(ctx, accountID, model.FriendshipStatusAccepted)
	if err != nil {
		return nil, err
	}
	reverse, err := svcCtx.FriendshipModel.ListByFriendStatus(ctx, accountID, model.FriendshipStatusAccepted)
	if err != nil {
		return nil, err
	}
	seen := make(map[string]struct{}, len(forward)+len(reverse))
	out := make([]string, 0, len(forward)+len(reverse))
	add := func(id string) {
		if id == "" || id == accountID {
			return
		}
		if _, ok := seen[id]; ok {
			return
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	for _, row := range forward {
		add(row.FriendAccountId)
	}
	for _, row := range reverse {
		add(row.AccountId)
	}
	return out, nil
}

// friendSetOf 构造好友集合，供单条动态的可见性判定。
func friendSetOf(ctx context.Context, svcCtx *svc.ServiceContext, accountID string) (map[string]struct{}, error) {
	ids, err := friendIDs(ctx, svcCtx, accountID)
	if err != nil {
		return nil, err
	}
	set := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		set[id] = struct{}{}
	}
	return set, nil
}

// canView 判定 viewer 是否可见一条动态：
//   - 作者本人：任意可见范围；
//   - private：只有作者；
//   - public：任何登录账号；
//   - friends：作者 + accepted 好友。
func canView(viewer string, row *momentmodel.Moment, friends map[string]struct{}) bool {
	if row == nil || viewer == "" {
		return false
	}
	if row.AuthorId == viewer {
		return true
	}
	switch row.Visibility {
	case momentmodel.VisibilityPublic:
		return true
	case momentmodel.VisibilityFriends:
		_, ok := friends[row.AuthorId]
		return ok
	default:
		return false
	}
}

// resolveMoment 按 moments.public_id 或内部十进制 id 读取一条未删除动态。
// 公共 id 合法但不存在 → NotFound；畸形数字 → InvalidArgument。
func resolveMoment(ctx context.Context, svcCtx *svc.ServiceContext, ref string) (*momentmodel.Moment, error) {
	trimmed := strings.TrimSpace(ref)
	if trimmed == "" {
		return nil, apperror.InvalidArgumentField(errMomentIDRequired, "moment_id")
	}
	if id, err := strconv.ParseInt(trimmed, 10, 64); err == nil {
		row, err := svcCtx.MomentModel.FindByID(ctx, id)
		if err != nil {
			if errors.Is(err, momentmodel.ErrNotFound) {
				return nil, apperror.NotFound(errMomentNotFound)
			}
			return nil, err
		}
		return row, nil
	}
	if !strings.HasPrefix(trimmed, "mom_") {
		return nil, apperror.InvalidArgumentField("moment_id must be a mom_ public id", "moment_id")
	}
	row, err := svcCtx.MomentModel.FindByPublicID(ctx, trimmed)
	if err != nil {
		if errors.Is(err, momentmodel.ErrNotFound) {
			return nil, apperror.NotFound(errMomentNotFound)
		}
		return nil, err
	}
	return row, nil
}

// resolveMediaIDs 把入站 med_ 公共 id 解析成 media_objects 的内部 bigint。
// 非 med_（旧数字 id）在 180 天兼容窗口内原样解析；解析失败整次发布失败，
// 不接受部分图片（避免用户以为发成功了）。
func resolveMediaIDs(ctx context.Context, svcCtx *svc.ServiceContext, refs []string) ([]int64, error) {
	if len(refs) == 0 {
		return nil, nil
	}
	out := make([]int64, 0, len(refs))
	seen := make(map[int64]struct{}, len(refs))
	for _, raw := range refs {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			return nil, apperror.InvalidArgumentField("media_id is required", "media_ids")
		}
		if id, err := strconv.ParseInt(trimmed, 10, 64); err == nil && id > 0 {
			if _, ok := seen[id]; ok {
				continue
			}
			seen[id] = struct{}{}
			out = append(out, id)
			continue
		}
		if svcCtx.Directory == nil {
			return nil, apperror.Internal("public id directory is not configured")
		}
		resolved, err := svcCtx.Directory.Media(ctx, trimmed)
		if err != nil {
			if errors.Is(err, momentmodel.ErrNotFound) {
				return nil, apperror.NotFound("media not found")
			}
			return nil, err
		}
		id, err := strconv.ParseInt(strings.TrimSpace(resolved.Internal), 10, 64)
		if err != nil || id <= 0 {
			return nil, apperror.Internal("public id directory returned an invalid media id")
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out, nil
}

// accountPublicIDs 批量把内部 account_id 映射为 hum_ 公共 id；未配置 directory 时返回 nil。
func accountPublicIDs(ctx context.Context, svcCtx *svc.ServiceContext, internalIDs []string) (map[string]string, error) {
	if svcCtx == nil || svcCtx.Directory == nil || len(internalIDs) == 0 {
		return nil, nil
	}
	return svcCtx.Directory.AccountPublicIDs(ctx, internalIDs)
}

// mediaPublicIDs 批量把内部 media_id 映射为 med_ 公共 id；未配置 directory 时返回 nil。
func mediaPublicIDs(ctx context.Context, svcCtx *svc.ServiceContext, internalIDs []int64) (map[int64]string, error) {
	out := make(map[int64]string, len(internalIDs))
	if svcCtx == nil || svcCtx.Directory == nil || len(internalIDs) == 0 {
		return out, nil
	}
	refs := make([]string, 0, len(internalIDs))
	for _, id := range internalIDs {
		refs = append(refs, strconv.FormatInt(id, 10))
	}
	mapped, err := svcCtx.Directory.MediaPublicIDs(ctx, refs)
	if err != nil {
		return nil, err
	}
	for _, id := range internalIDs {
		if public := mapped[strconv.FormatInt(id, 10)]; public != "" {
			out[id] = public
		}
	}
	return out, nil
}

// publicIDOrInternal 返回公共 id；缺失时回退内部 id（兼容旧数据/单测）。
func publicIDOrInternal(publicIDs map[string]string, internal string) string {
	if public := publicIDs[internal]; public != "" {
		return public
	}
	return internal
}

// clampFeedLimit 把分页大小收敛到 1..50，0/负值取默认 20。
func clampFeedLimit(limit int32) int {
	if limit <= 0 {
		return defaultFeedLimit
	}
	if int(limit) > maxFeedLimit {
		return maxFeedLimit
	}
	return int(limit)
}

// formatTime 把 time 渲染成 RFC3339(UTC)；零值返回空串。
func formatTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}
