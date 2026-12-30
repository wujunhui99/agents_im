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
	// maxInviteCodeLen 是输入校验上限：兼容存量 16 位邀请码与新 8 位邀请码。
	maxInviteCodeLen = 32
	// inviteCodeLen 是新生成邀请码的固定长度（Issue #722）。
	inviteCodeLen = 8

	defaultMemberPageLimit = 20
	maxMemberPageLimit     = 100
)

// 邀请码字符集（Issue #722）：
//   - 字母：ASCII 大小写字母（A-Za-z）
//   - 数字：0-9
//   - 安全符号：!@#$%^&*_-+=?（不含空白、引号、斜杠/反斜杠和尖括号）
//
// 新生成的邀请码固定 8 位，且必须同时包含字母、数字和安全符号各至少一个，
// 随机数全部来自 crypto/rand。校验只做 TrimSpace、非空和长度 <= 32 的检查，
// 不限制字符集，因此存量 16 位 base62（0-9A-Za-z）邀请码仍可加入；
// 不迁移、不重发存量邀请码。
const (
	inviteLetters  = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"
	inviteDigits   = "0123456789"
	inviteSpecials = "!@#$%^&*_-+=?"
	inviteAlphabet = inviteLetters + inviteDigits + inviteSpecials
)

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

// validateInviteCode 去除首尾空白后只检查非空与长度上限。
// 不裁剪或改写内部字符，保留安全符号等合法字符，同时兼容存量 16 位邀请码。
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

// randomInviteByte 使用 crypto/rand 从给定字符集中均匀采样一个字符。
func randomInviteByte(alphabet string) (byte, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(int64(len(alphabet))))
	if err != nil {
		return 0, err
	}
	return alphabet[n.Int64()], nil
}

// newInviteCode 生成 8 位邀请码（字母 + 数字 + 安全符号）：
// 先分别从字母、数字、安全符号集合各取一个字符保证三类齐全，
// 再从完整字符集补齐其余位，最后用 crypto/rand 做 Fisher-Yates 洗牌，
// 避免各类别位置固定。唯一性由 organizations_invite_code_uidx 兜底，
// 冲突时由创建逻辑重试。
func newInviteCode() (string, error) {
	code := make([]byte, 0, inviteCodeLen)
	for _, alphabet := range []string{inviteLetters, inviteDigits, inviteSpecials} {
		ch, err := randomInviteByte(alphabet)
		if err != nil {
			return "", err
		}
		code = append(code, ch)
	}
	for len(code) < inviteCodeLen {
		ch, err := randomInviteByte(inviteAlphabet)
		if err != nil {
			return "", err
		}
		code = append(code, ch)
	}
	for i := len(code) - 1; i > 0; i-- {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(i+1)))
		if err != nil {
			return "", err
		}
		j := int(n.Int64())
		code[i], code[j] = code[j], code[i]
	}
	return string(code), nil
}

func formatTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}
