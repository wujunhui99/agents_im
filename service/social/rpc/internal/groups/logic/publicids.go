package logic

import (
	"context"
	"errors"
	"strings"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/publicid"
	publicidpg "github.com/wujunhui99/agents_im/pkg/publicid/pg"
	"github.com/wujunhui99/agents_im/service/social/rpc/internal/groups/model"
	"github.com/wujunhui99/agents_im/service/social/rpc/internal/groups/svc"
	groups "github.com/wujunhui99/agents_im_protocol/groups/v1"

	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

// 本文件集中处理 issue #704 的双层 ID：
//   - 入站：grp_... / hum_... 公共 id 先在边界解析成内部 id，再进入既有业务规则；
//     旧数字（及其它历史）id 原样透传，保证 180 天兼容期内老客户端/老数据行为不变。
//   - 出站：proto 的内部字段保持内部值，另外填充 Public* 字段；公共 id 缺失时回退
//     内部 id（旧数据/未配置 directory 的单测），与 BFF 的 publicOrInternal 一致。

// resolveGroupID 把入站 group_id 解析为内部 group_id。
// grp_... 必须能在 directory 命中，否则返回 NotFound；非公共 id（旧数字等）直接
// 透传，由 GroupsModel 保持原有 NotFound/权限语义。
func resolveGroupID(ctx context.Context, svcCtx *svc.ServiceContext, ref string) (string, error) {
	ref, err := validateRequiredID(ref, "group_id")
	if err != nil {
		return "", err
	}
	if svcCtx == nil || svcCtx.Directory == nil {
		return ref, nil
	}
	resolved, err := svcCtx.Directory.Group(ctx, ref)
	if err == nil && resolved.Internal != "" {
		return resolved.Internal, nil
	}
	if err != nil && !errors.Is(err, sqlx.ErrNotFound) {
		return "", err
	}
	if isPublicRef(ref, publicid.KindGrp) {
		return "", apperror.NotFound("group not found")
	}
	return ref, nil
}

// resolveAccountID 把入站用户引用解析为内部 account_id。
// hum_... 必须能在 directory 命中，否则返回 NotFound；非公共 id 透传，保持
// 原有成员/权限判定（Forbidden 等）不变。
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
	if isPublicRef(ref, publicid.KindHum) {
		return "", apperror.NotFound(field + " not found")
	}
	return ref, nil
}

// resolveOptionalAccountID 是 resolveAccountID 的可选版本：空值保持空值。
func resolveOptionalAccountID(ctx context.Context, svcCtx *svc.ServiceContext, ref, field string) (string, error) {
	if strings.TrimSpace(ref) == "" {
		return "", nil
	}
	return resolveAccountID(ctx, svcCtx, ref, field)
}

// resolveAccountIDs 批量把入站用户引用解析为内部 account_id（CreateGroup 的成员
// 列表最多 200 个，用一次 directory 批量查询而不是 N 次单查）。
// 公共 id 无法命中 -> NotFound；非公共 id 透传，保持旧行为。
func resolveAccountIDs(ctx context.Context, svcCtx *svc.ServiceContext, refs []string, field string) ([]string, error) {
	cleaned := make([]string, 0, len(refs))
	for _, ref := range refs {
		validated, err := validateRequiredID(ref, field)
		if err != nil {
			return nil, err
		}
		cleaned = append(cleaned, validated)
	}
	if svcCtx == nil || svcCtx.Directory == nil {
		return cleaned, nil
	}
	resolved, err := svcCtx.Directory.Accounts(ctx, cleaned)
	if err != nil {
		return nil, err
	}
	byRef := make(map[string]publicidpg.Resolved, len(resolved)*2)
	for _, item := range resolved {
		if item.Internal != "" {
			byRef[item.Internal] = item
		}
		if item.Public != "" {
			byRef[item.Public] = item
		}
	}
	out := make([]string, 0, len(cleaned))
	for _, ref := range cleaned {
		if item, ok := byRef[ref]; ok && item.Internal != "" {
			out = append(out, item.Internal)
			continue
		}
		if isPublicRef(ref, publicid.KindHum) {
			return nil, apperror.NotFound(field + " not found")
		}
		out = append(out, ref)
	}
	return out, nil
}

// resolveGroupMemberIDs 先批量解析每个成员引用，再复用原有校验（去重、上限、creator 置首）。
func resolveGroupMemberIDs(ctx context.Context, svcCtx *svc.ServiceContext, creatorUserID string, rawMemberUserIDs []string) ([]string, error) {
	resolved, err := resolveAccountIDs(ctx, svcCtx, rawMemberUserIDs, "member_user_ids")
	if err != nil {
		return nil, err
	}
	return validateGroupMemberIDs(creatorUserID, resolved)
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

// groupPublicID 返回群的对外 id；旧行 public_id 为空时回退内部 id。
func groupPublicID(g *model.Groups) string {
	if g == nil {
		return ""
	}
	if g.PublicId != "" {
		return g.PublicId
	}
	return g.GroupId
}

// memberResponse 构造单成员响应，补齐 PublicGroupId/PublicUserId。
func memberResponse(ctx context.Context, svcCtx *svc.ServiceContext, group *model.Groups, m *model.GroupMembers, alreadyMember bool) (*groups.MemberResponse, error) {
	publicUsers, err := accountPublicIDs(ctx, svcCtx, []string{m.AccountId})
	if err != nil {
		return nil, err
	}
	return &groups.MemberResponse{
		Member:        toGroupMember(m, groupPublicID(group), publicIDOrInternal(publicUsers, m.AccountId)),
		AlreadyMember: alreadyMember,
	}, nil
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

// isNotFoundError 判断错误是否为业务 NotFound（用于 IsMember 这类谓词接口：
// 找不到群/用户按“非成员”处理，与既有语义一致）。
func isNotFoundError(err error) bool {
	var appErr *apperror.Error
	return errors.As(err, &appErr) && appErr.Code == apperror.CodeNotFound
}
