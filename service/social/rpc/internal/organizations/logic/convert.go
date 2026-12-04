package logic

import (
	"strconv"
	"strings"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/service/social/rpc/internal/organizations/model"
	orgpb "github.com/wujunhui99/agents_im_protocol/org/v1"
)

// toOrganization 把 organizations 行映射为 proto。内部 org_id 保持内部值，
// 另填 public_org_id；invite_code 只回给成员（调用方负责鉴权）。
func toOrganization(org *model.Organization, currentRole string, memberCount int64) *orgpb.Organization {
	if org == nil {
		return nil
	}
	return &orgpb.Organization{
		OrgId:           strconv.FormatInt(org.OrgId, 10),
		PublicOrgId:     organizationPublicID(org),
		Name:            org.Name,
		Description:     org.Description,
		AvatarMediaId:   formatMediaID(org.AvatarMediaId),
		MaxMembers:      int32(org.MaxMembers),
		MemberCount:     int32(memberCount),
		CurrentUserRole: currentRole,
		InviteCode:      org.InviteCode,
		CreatedBy:       org.CreatedBy,
		CreatedAt:       formatTime(org.CreatedAt),
		UpdatedAt:       formatTime(org.UpdatedAt),
		Status:          organizationStatusToString(org.Status),
	}
}

// toOrganizationMember 把成员行映射为 proto。展示资料（display_name/avatar）
// 属 user 域，由 BFF 聚合 user-rpc 补全；account_kind 由 directory 批量补齐。
func toOrganizationMember(member *model.OrganizationMember, publicOrgID, publicAccountID, accountKind string) *orgpb.OrganizationMember {
	if member == nil {
		return nil
	}
	return &orgpb.OrganizationMember{
		OrgId:           strconv.FormatInt(member.OrgId, 10),
		PublicOrgId:     publicOrgID,
		AccountId:       member.AccountId,
		PublicAccountId: publicAccountID,
		Role:            organizationRoleToString(member.Role),
		Status:          organizationMemberStatusToString(member.Status),
		JoinedAt:        formatTime(member.JoinedAt),
		AccountKind:     accountKind,
	}
}

// formatMediaID 把内部 bigint media id 转成 wire 的十进制字符串；0 表示无头像。
func formatMediaID(mediaID int64) string {
	if mediaID <= 0 {
		return ""
	}
	return strconv.FormatInt(mediaID, 10)
}

// parseMediaID 解析入站 avatar_media_id：空表示未提供（不修改），0 表示无头像。
func parseMediaID(value, field string) (int64, bool, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0, false, nil
	}
	id, err := strconv.ParseInt(value, 10, 64)
	if err != nil || id < 0 {
		return 0, false, apperror.InvalidArgument(field + " is invalid")
	}
	return id, true, nil
}
