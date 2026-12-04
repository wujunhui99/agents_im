package logic

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/service/social/rpc/internal/organizations/model"
)

const (
	maxOrganizationNameRunes        = 64
	maxOrganizationDescriptionRunes = 256
	maxInviteCodeLen                = 32
	inviteCodeLen                   = 16

	defaultMemberPageLimit = 20
	maxMemberPageLimit     = 100
)

// inviteAlphabet 与 pkg/publicid 的 base62 字母表一致；邀请码不是 public id，
// 但同样要求大小写敏感、无歧义（0-9A-Za-z）。
const inviteAlphabet = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"

// --- role / status 字符串映射 ---

func organizationRoleToString(role int64) string {
	switch role {
	case model.OrgRoleOwner:
		return "owner"
	case model.OrgRoleAdmin:
		return "admin"
	default:
		return "member"
	}
}

func organizationStatusToString(status int64) string {
	if status == model.OrgStatusDissolved {
		return "dissolved"
	}
	return "active"
}

func organizationMemberStatusToString(status int64) string {
	switch status {
	case model.OrgMemberStatusLeft:
		return "left"
	case model.OrgMemberStatusBanned:
		return "banned"
	default:
		return "active"
	}
}

// isManagerRole 判断角色是否可邀请/移除成员、修改组织资料。
func isManagerRole(role int64) bool {
	return role == model.OrgRoleOwner || role == model.OrgRoleAdmin
}

// --- 输入校验 ---

func validateOrganizationName(value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", apperror.InvalidArgument("name is required")
	}
	if len([]rune(value)) > maxOrganizationNameRunes {
		return "", apperror.InvalidArgument(fmt.Sprintf("name must be %d characters or fewer", maxOrganizationNameRunes))
	}
	return value, nil
}

func validateOrganizationDescription(value string) (string, error) {
	value = strings.TrimSpace(value)
	if len([]rune(value)) > maxOrganizationDescriptionRunes {
		return "", apperror.InvalidArgument(fmt.Sprintf("description must be %d characters or fewer", maxOrganizationDescriptionRunes))
	}
	return value, nil
}

// validateCreateMaxMembers 解析创建时的 max_members：0 表示用默认值；超过硬顶拒绝。
func validateCreateMaxMembers(requested int32, defaultMax, hardCap int) (int64, error) {
	if requested == 0 {
		return int64(defaultMax), nil
	}
	if requested < 0 {
		return 0, apperror.InvalidArgument("max_members must be positive")
	}
	if int(requested) > hardCap {
		return 0, apperror.InvalidArgument(fmt.Sprintf("max_members must not exceed %d", hardCap))
	}
	return int64(requested), nil
}

// validateUpdateMaxMembers 解析更新时的 max_members：<=0 表示不修改。
func validateUpdateMaxMembers(requested int32, hardCap int) (int64, bool, error) {
	if requested == 0 {
		return 0, false, nil
	}
	if requested < 0 {
		return 0, false, apperror.InvalidArgument("max_members must be positive")
	}
	if int(requested) > hardCap {
		return 0, false, apperror.InvalidArgument(fmt.Sprintf("max_members must not exceed %d", hardCap))
	}
	return int64(requested), true, nil
}

// validateAddedRole 只允许邀请 admin/member；owner 只能由创建产生（转让留 P2）。
func validateAddedRole(raw string) (int64, string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "member":
		return model.OrgRoleMember, "member", nil
	case "admin":
		return model.OrgRoleAdmin, "admin", nil
	case "owner":
		return 0, "", apperror.InvalidArgument("owner role cannot be assigned; ownership transfer is P2")
	default:
		return 0, "", apperror.InvalidArgument("role must be admin or member")
	}
}

func validateInviteCode(value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", apperror.InvalidArgument("invite_code is required")
	}
	if len(value) > maxInviteCodeLen {
		return "", apperror.InvalidArgument("invite_code is invalid")
	}
	return value, nil
}

func validateMemberPage(limit, offset int32) (int64, int64) {
	if limit <= 0 {
		limit = defaultMemberPageLimit
	}
	if limit > maxMemberPageLimit {
		limit = maxMemberPageLimit
	}
	if offset < 0 {
		offset = 0
	}
	return int64(limit), int64(offset)
}

// --- 成员/权限辅助 ---

// requireActiveMember 返回请求者在组织内的 active 成员行；非成员返回 Forbidden。
func requireActiveMember(ctx context.Context, membersModel model.OrganizationMembersModel, orgID int64, accountID string) (*model.OrganizationMember, error) {
	member, err := membersModel.FindOne(ctx, orgID, accountID)
	if err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return nil, apperror.Forbidden("requester is not an organization member")
		}
		return nil, err
	}
	if member.Status != model.OrgMemberStatusActive {
		return nil, apperror.Forbidden("requester is not an organization member")
	}
	return member, nil
}

// ensureManager 校验操作者是 owner/admin。
func ensureManager(ctx context.Context, membersModel model.OrganizationMembersModel, orgID int64, accountID string) (*model.OrganizationMember, error) {
	member, err := requireActiveMember(ctx, membersModel, orgID, accountID)
	if err != nil {
		return nil, err
	}
	if !isManagerRole(member.Role) {
		return nil, apperror.Forbidden("only organization owner or admin can manage the organization")
	}
	return member, nil
}

func memberLimitReached(maxMembers int64) error {
	return apperror.OrgMemberLimitReached(fmt.Sprintf("organization member limit reached (%d)", maxMembers))
}

// newInviteCode 生成 16 位 base62 邀请码。使用 crypto/rand；唯一性由
// organizations_invite_code_uidx 兜底，冲突时创建逻辑重试。
func newInviteCode() (string, error) {
	base := big.NewInt(int64(len(inviteAlphabet)))
	var code strings.Builder
	code.Grow(inviteCodeLen)
	for i := 0; i < inviteCodeLen; i++ {
		n, err := rand.Int(rand.Reader, base)
		if err != nil {
			return "", err
		}
		code.WriteByte(inviteAlphabet[n.Int64()])
	}
	return code.String(), nil
}

func formatTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}
