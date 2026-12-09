package logic

import (
	"context"
	"errors"
	"strings"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/publicid"
	publicidpg "github.com/wujunhui99/agents_im/pkg/publicid/pg"
	"github.com/wujunhui99/agents_im/service/social/rpc/internal/friends/svc"

	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

// 本文件集中处理 issue #704 的双层 ID：
//   - 入站：hum_... 公共 id 先在边界解析成内部 account_id，再进入 friendships 查询；
//     旧数字（及其它历史）id 原样透传，保证 180 天兼容期内行为不变。
//   - 出站：Friendship 的内部字段保持内部值，另外用批量 directory 查询填充
//     PublicUserId/PublicFriendId；公共 id 缺失时回退内部 id。

// resolveAccountID 把入站用户引用解析为内部 account_id。
// hum_/agt_ 公共 id 必须能在 directory 命中，否则返回 NotFound；非公共 id 透传，
// 保持原有校验/关系判定语义。Agent 与人类都是一等好友对象（issue #704）。
func resolveAccountID(ctx context.Context, svcCtx *svc.ServiceContext, ref, field string) (string, error) {
	ref, err := validateRequiredID(ref, field)
	if err != nil {
		return "", err
	}
	if svcCtx == nil || svcCtx.Directory == nil {
		return ref, nil
	}
	resolved, err := svcCtx.Directory.Account(ctx, ref)
	if err == nil && resolved.Internal != "" {
		return resolved.Internal, nil
	}
	if err != nil && !errors.Is(err, sqlx.ErrNotFound) {
		return "", err
	}
	if isPublicRef(ref, publicid.KindHum) || isPublicRef(ref, publicid.KindAgt) {
		return "", apperror.NotFound(field + " not found")
	}
	return ref, nil
}

// resolveFriendshipPair 校验并解析 user_id/friend_id。自反判定放在解析之后，
// 这样 hum_<x> 与 x 的内部 id 混用也会被识别为同一用户。
func resolveFriendshipPair(ctx context.Context, svcCtx *svc.ServiceContext, userID, friendID string) (string, string, error) {
	if _, _, err := validateFriendshipPair(userID, friendID); err != nil {
		return "", "", err
	}
	userID, err := resolveAccountID(ctx, svcCtx, userID, "user_id")
	if err != nil {
		return "", "", err
	}
	friendID, err = resolveAccountID(ctx, svcCtx, friendID, "friend_id")
	if err != nil {
		return "", "", err
	}
	if userID == friendID {
		return "", "", apperror.InvalidArgument("user_id and friend_id must be different")
	}
	return userID, friendID, nil
}

// accountPublicIDs 批量把内部 account_id 映射为 hum_... 公共 id。
// nil/未配置 directory 时返回 nil（调用方回退内部 id，供单测与旧数据使用）。
func accountPublicIDs(ctx context.Context, svcCtx *svc.ServiceContext, internalIDs []string) (map[string]string, error) {
	if svcCtx == nil || svcCtx.Directory == nil {
		return nil, nil
	}
	ids := publicidpg.TrimmedPublicIDs(internalIDs)
	if len(ids) == 0 {
		return nil, nil
	}
	return svcCtx.Directory.AccountPublicIDs(ctx, ids)
}

// publicIDOrInternal 返回公共 id；缺失时回退内部 id（兼容旧数据/BFF）。
func publicIDOrInternal(publicIDs map[string]string, internal string) string {
	if public := publicIDs[internal]; public != "" {
		return public
	}
	return internal
}

// isPublicRef 判断 ref 是否带有某类实体的公共 id 前缀（不校验正文，正文是否
// 合法交给 directory 命中与否决定）。
func isPublicRef(ref string, kind publicid.Kind) bool {
	prefix, err := kind.Prefix()
	if err != nil {
		return false
	}
	return strings.HasPrefix(strings.TrimSpace(ref), prefix+"_")
}
