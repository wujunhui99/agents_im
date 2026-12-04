package logic

import (
	"strconv"
	"time"

	"github.com/wujunhui99/agents_im/service/social/rpc/internal/groups/model"
	groups "github.com/wujunhui99/agents_im_protocol/groups/v1"
)

// toGroup 把 groups 行映射为 proto。group 表无 announcement/avatar 列：
// announcement 沿用 description，avatar 字段恒空（与历史行为一致）。
// 内部 group_id 保持内部值，另填 public_group_id（issue #704）。
func toGroup(g *model.Groups, currentUserRole, publicOrgID string) *groups.Group {
	orgID, publicOrg := groupOrgIDs(g, map[string]string{strconv.FormatInt(g.OrgId.Int64, 10): publicOrgID})
	return &groups.Group{
		GroupId:         g.GroupId,
		PublicGroupId:   groupPublicID(g),
		Name:            g.Name,
		Description:     g.Description,
		Announcement:    g.Description,
		CreatorUserId:   g.CreatorAccountId,
		CurrentUserRole: currentUserRole,
		CreatedAt:       formatTime(g.CreatedAt),
		UpdatedAt:       formatTime(g.UpdatedAt),
		OrgId:           orgID,
		PublicOrgId:     publicOrg,
	}
}

// toGroupMember 把 group_members 行映射为 proto。
// profile 字段（display_name/name/avatar_*）属 user 域，由 BFF 聚合 user-rpc 补全，rpc 留空。
// 内部 group_id/user_id 保持内部值，另填 public_group_id/public_user_id（issue #704）。
func toGroupMember(m *model.GroupMembers, publicGroupID, publicUserID string) *groups.GroupMember {
	if publicGroupID == "" {
		publicGroupID = m.GroupId
	}
	if publicUserID == "" {
		publicUserID = m.AccountId
	}
	member := &groups.GroupMember{
		GroupId:       m.GroupId,
		PublicGroupId: publicGroupID,
		UserId:        m.AccountId,
		PublicUserId:  publicUserID,
		Role:          memberRoleToString(m.Role),
		State:         memberStateToString(m.Status),
		JoinedAt:      formatTime(m.JoinTime),
	}
	if m.LeftAt.Valid {
		member.LeftAt = formatTime(m.LeftAt.Time)
	}
	return member
}

func formatTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}
