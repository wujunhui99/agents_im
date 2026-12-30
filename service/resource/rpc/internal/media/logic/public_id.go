package logic

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/publicid"
	"github.com/wujunhui99/agents_im/service/resource/rpc/internal/media/model"
	"github.com/wujunhui99/agents_im/service/resource/rpc/internal/media/svc"
)

// 对外 public_id 层（issue #704）：入站同时接受 med_/hum_ public id 与旧数字 id（180 天兼容
// 窗口），出站尽量带 public 字段。解析/映射走 svcCtx.Directory（只读共享库投影），media-rpc
// 不新增 rpc 依赖、保持叶子。内部 media_id/uploader_id 仍是既有雪花/十进制主键，逻辑与存储不变。

// directoryOf 返回注入的 public_id 目录；未接线（单测/旧部署）时为 nil。
func directoryOf(svcCtx *svc.ServiceContext) svc.PublicIDDirectory {
	if svcCtx == nil {
		return nil
	}
	return svcCtx.Directory
}

// isRegisteredPublicPrefix 判断 value 形如 <已注册前缀>_...（不论 body 是否合法），用于把
// "hum_短" 这类畸形 public id 报 InvalidArgument，而不是当成旧数字 id 放行。
func isRegisteredPublicPrefix(value string) bool {
	prefix, _, ok := strings.Cut(value, "_")
	if !ok || prefix == "" {
		return false
	}
	_, ok = publicid.LookupPrefix(prefix)
	return ok
}

// resolveMediaID 把入站 media 引用解析成内部雪花 id：med_... 走 Directory，旧数字 id 直接
// 解析（不查库，保持既有无目录依赖的快速路径）。畸形/未知 → InvalidArgument，public id
// 合法但库中不存在 → NotFound。
func resolveMediaID(ctx context.Context, svcCtx *svc.ServiceContext, ref string) (int64, error) {
	ref = strings.TrimSpace(ref)
	if id, err := parseMediaID(ref); err == nil {
		return id, nil
	}
	kind, ok := publicid.KindOf(ref)
	if !ok {
		return 0, apperror.InvalidArgument("media_id must be a positive integer or a med_ public id")
	}
	if kind != publicid.KindMed {
		return 0, apperror.InvalidArgument("media_id must be a med_ public id")
	}
	dir := directoryOf(svcCtx)
	if dir == nil {
		return 0, apperror.Internal("public id directory is not configured")
	}
	resolved, err := dir.Media(ctx, ref)
	if err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return 0, apperror.NotFound("media object not found")
		}
		return 0, err
	}
	id, err := strconv.ParseInt(strings.TrimSpace(resolved.Internal), 10, 64)
	if err != nil || id <= 0 {
		return 0, apperror.Internal("public id directory returned an invalid internal media id")
	}
	return id, nil
}

// resolveOwnerUserID 把入站 account 引用解析成内部 account_id：hum_... 走 Directory，旧数字
// （或历史任意文本）原样返回。hum_ 合法但库中不存在 → NotFound；畸形/错误前缀 → InvalidArgument。
func resolveOwnerUserID(ctx context.Context, svcCtx *svc.ServiceContext, ref string) (string, error) {
	ref, err := validateMediaIDComponent(ref, "owner_user_id")
	if err != nil {
		return "", err
	}
	kind, ok := publicid.KindOf(ref)
	if !ok {
		if isRegisteredPublicPrefix(ref) {
			return "", apperror.InvalidArgument("owner_user_id is malformed")
		}
		// 旧数字 id（以及历史调用方传的任意文本）保持原样，交给既有 ownership 比较。
		return ref, nil
	}
	// Agents own media too (issue #715): both account kinds live in the
	// accounts directory, so hum_ and agt_ public ids are accepted here and
	// resolved to the internal account id used for ownership checks.
	if kind != publicid.KindHum && kind != publicid.KindAgt {
		return "", apperror.InvalidArgument("owner_user_id must be a hum_ or agt_ public id")
	}
	dir := directoryOf(svcCtx)
	if dir == nil {
		return "", apperror.Internal("public id directory is not configured")
	}
	resolved, err := dir.Account(ctx, ref)
	if err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return "", apperror.NotFound("account not found")
		}
		return "", err
	}
	internal := strings.TrimSpace(resolved.Internal)
	if internal == "" {
		return "", apperror.Internal("public id directory returned an empty internal account id")
	}
	return internal, nil
}

// newMediaPublicID 铸一条 med_ public id。crypto/rand 失败是真正的内部错误，交由 rpcerror 兜底
// 成 Internal（保留 cause 供服务端按 trace_id 排查）。
func newMediaPublicID() (string, error) {
	publicID, err := publicid.New(publicid.KindMed)
	if err != nil {
		return "", fmt.Errorf("allocate media public id: %w", err)
	}
	return publicID, nil
}

// mediaPublicID 返回 media 行的对外 id：优先行内 public_id；存量行 public_id 为空（迁移前/旧
// 数据）时用 Directory 映射，仍拿不到则回退内部 id（兼容窗口内的既有行为）。
func mediaPublicID(ctx context.Context, svcCtx *svc.ServiceContext, media *model.MediaObjects) string {
	if media == nil {
		return ""
	}
	if publicID := strings.TrimSpace(media.PublicId); publicID != "" {
		return publicID
	}
	internal := formatMediaID(media.MediaId)
	dir := directoryOf(svcCtx)
	if dir == nil {
		return internal
	}
	publicIDs, err := dir.MediaPublicIDs(ctx, []string{internal})
	if err != nil {
		return internal
	}
	if publicID := strings.TrimSpace(publicIDs[internal]); publicID != "" {
		return publicID
	}
	return internal
}

// ownerPublicID 返回 uploader 的对外 id。account 已是 public id 时原样返回；Directory 不可用或
// 无映射时回退内部 id（不改变既有 owner_user_id 字段）。
func ownerPublicID(ctx context.Context, svcCtx *svc.ServiceContext, internalUserID string) string {
	internalUserID = strings.TrimSpace(internalUserID)
	if internalUserID == "" {
		return ""
	}
	if publicid.IsPublicID(internalUserID) {
		return internalUserID
	}
	dir := directoryOf(svcCtx)
	if dir == nil {
		return internalUserID
	}
	publicIDs, err := dir.AccountPublicIDs(ctx, []string{internalUserID})
	if err != nil {
		return internalUserID
	}
	if publicID := strings.TrimSpace(publicIDs[internalUserID]); publicID != "" {
		return publicID
	}
	return internalUserID
}
