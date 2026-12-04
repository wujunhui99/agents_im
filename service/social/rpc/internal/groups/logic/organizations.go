package logic

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/service/social/rpc/internal/groups/model"
	"github.com/wujunhui99/agents_im/service/social/rpc/internal/groups/svc"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

// 本文件是 groups 域对 organization 域的只读依赖（issue #704）：
//   - groups.org_id 非空 = 组织群；null = 个人/独立群；
//   - 组织群默认只有该组织的 active 成员可以创建/加入/被添加（跨组织/访客 P2）。

// resolveOrganizationID 把入站 org_id（org_ 公共 id 或旧数字）解析为内部 bigint。
// 群归属组织必须真实存在；解析失败统一 NotFound。
func resolveOrganizationID(ctx context.Context, svcCtx *svc.ServiceContext, ref string) (int64, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return 0, nil
	}
	if len([]rune(ref)) > 64 {
		return 0, apperror.InvalidArgument("org_id must be 64 characters or fewer")
	}
	if svcCtx.Organizations == nil {
		id, err := strconv.ParseInt(ref, 10, 64)
		if err != nil || id <= 0 {
			return 0, apperror.InvalidArgument("org_id is invalid")
		}
		return id, nil
	}
	resolved, err := svcCtx.Organizations.Organization(ctx, ref)
	if err == nil && resolved.Internal != "" {
		id, parseErr := strconv.ParseInt(resolved.Internal, 10, 64)
		if parseErr != nil || id <= 0 {
			return 0, apperror.NotFound("organization not found")
		}
		return id, nil
	}
	if err != nil && !errors.Is(err, sqlx.ErrNotFound) {
		return 0, err
	}
	return 0, apperror.NotFound("organization not found")
}

// ensureOrganizationMember 校验 account 是组织的 active 成员，否则 Forbidden。
// Organizations 未配置时（单测/旧部署）视为放行，保持既有 groups 行为。
func ensureOrganizationMember(ctx context.Context, svcCtx *svc.ServiceContext, orgID int64, accountID string) error {
	if orgID <= 0 || svcCtx.Organizations == nil {
		return nil
	}
	ok, err := svcCtx.Organizations.OrganizationMember(ctx, strconv.FormatInt(orgID, 10), accountID)
	if err != nil {
		return err
	}
	if !ok {
		return apperror.Forbidden("account is not an organization member")
	}
	return nil
}

// organizationPublicIDs 批量返回群列表里引用到的组织的 public_org_id。
func organizationPublicIDs(ctx context.Context, svcCtx *svc.ServiceContext, rows []*model.Groups) (map[string]string, error) {
	if svcCtx.Organizations == nil || len(rows) == 0 {
		return nil, nil
	}
	ids := make([]string, 0, len(rows))
	for _, row := range rows {
		if row != nil && row.OrgId.Valid && row.OrgId.Int64 > 0 {
			ids = append(ids, strconv.FormatInt(row.OrgId.Int64, 10))
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	return svcCtx.Organizations.OrganizationPublicIDs(ctx, ids)
}

// groupOrgIDs 返回群的内部 org_id 与对外 public_org_id；个人群两者都是空串。
func groupOrgIDs(g *model.Groups, publicOrgs map[string]string) (string, string) {
	if g == nil || !g.OrgId.Valid || g.OrgId.Int64 <= 0 {
		return "", ""
	}
	internal := strconv.FormatInt(g.OrgId.Int64, 10)
	if public := publicOrgs[internal]; public != "" {
		return internal, public
	}
	return internal, internal
}

// isOrganizationGroup 判断群是否归属组织。
func isOrganizationGroup(g *model.Groups) bool {
	return g != nil && g.OrgId.Valid && g.OrgId.Int64 > 0
}
