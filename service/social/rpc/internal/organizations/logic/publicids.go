package logic

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/publicid"
	publicidpg "github.com/wujunhui99/agents_im/pkg/publicid/pg"
	"github.com/wujunhui99/agents_im/service/social/rpc/internal/organizations/model"
	"github.com/wujunhui99/agents_im/service/social/rpc/internal/organizations/svc"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

// 本文件集中处理组织域的双层 ID：
//   - 入站：org_... / agt_... / hum_... 公共 id 在边界解析成内部 id；旧数字 id
//     原样兼容（180 天过渡期）。
//   - 出站：proto 的内部字段保留内部值，另填 Public* 字段；公共 id 缺失时回退
//     内部 id（旧数据/未配置 directory 的单测）。

// resolveOrganization 把入站 org_id（org_ 公共 id 或旧数字）解析为组织行。
func resolveOrganization(ctx context.Context, svcCtx *svc.ServiceContext, ref string) (*model.Organization, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return nil, apperror.InvalidArgument("org_id is required")
	}
	if len([]rune(ref)) > 64 {
		return nil, apperror.InvalidArgument("org_id must be 64 characters or fewer")
	}
	if strings.HasPrefix(ref, "org_") {
		org, err := svcCtx.OrganizationsModel.FindByPublicID(ctx, ref)
		if err != nil {
			return nil, organizationNotFound(err)
		}
		return org, nil
	}
	orgID, err := strconv.ParseInt(ref, 10, 64)
	if err != nil || orgID <= 0 {
		return nil, apperror.InvalidArgument("org_id is invalid")
	}
	org, err := svcCtx.OrganizationsModel.FindByID(ctx, orgID)
	if err != nil {
		return nil, organizationNotFound(err)
	}
	return org, nil
}

func organizationNotFound(err error) error {
	if errors.Is(err, model.ErrNotFound) {
		return apperror.NotFound("organization not found")
	}
	return err
}

// resolveAccountID 把入站账号引用（hum_/agt_ 公共 id 或旧内部 id）解析为内部
// account_id。账号必须存在：创建组织、邀请/加入、查询成员列表都依赖它。
func resolveAccountID(ctx context.Context, svcCtx *svc.ServiceContext, ref, field string) (string, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return "", apperror.InvalidArgument(field + " is required")
	}
	if len([]rune(ref)) > 64 {
		return "", apperror.InvalidArgument(field + " must be 64 characters or fewer")
	}
	if svcCtx == nil || svcCtx.Directory == nil {
		return ref, nil
	}
	resolved, err := svcCtx.Directory.Account(ctx, ref)
	if err != nil {
		if errors.Is(err, sqlx.ErrNotFound) || errors.Is(err, publicidpg.ErrNotFound) {
			return "", apperror.NotFound(field + " not found")
		}
		return "", err
	}
	if resolved.Internal == "" {
		return "", apperror.NotFound(field + " not found")
	}
	return resolved.Internal, nil
}

// accountPublicIDs 批量把内部 account_id 映射为 hum_/agt_ 公共 id。nil/未配置
// directory 时返回 nil，调用方回退内部 id。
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

// accountKinds 批量把内部 account_id 映射为 human/agent；缺失时为空。
func accountKinds(ctx context.Context, svcCtx *svc.ServiceContext, internalIDs []string) (map[string]string, error) {
	if svcCtx == nil || svcCtx.Directory == nil {
		return nil, nil
	}
	ids := publicidpg.TrimmedPublicIDs(internalIDs)
	if len(ids) == 0 {
		return nil, nil
	}
	return svcCtx.Directory.AccountKinds(ctx, ids)
}

func publicIDOrInternal(publicIDs map[string]string, internal string) string {
	if public := publicIDs[internal]; public != "" {
		return public
	}
	return internal
}

// organizationPublicID 返回组织对外 id；旧行 public_id 为空时回退内部 id。
func organizationPublicID(org *model.Organization) string {
	if org == nil {
		return ""
	}
	if org.PublicId != "" {
		return org.PublicId
	}
	return strconv.FormatInt(org.OrgId, 10)
}

// isPublicRef 判断 ref 是否带有某类实体的公共 id 前缀。
func isPublicRef(ref string, kind publicid.Kind) bool {
	prefix, err := kind.Prefix()
	if err != nil {
		return false
	}
	return strings.HasPrefix(strings.TrimSpace(ref), prefix+"_")
}
