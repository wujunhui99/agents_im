package organizations

import (
	"context"
	"strings"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/organizations/svc"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/organizations/types"
	orgpb "github.com/wujunhui99/agents_im_protocol/org/v1"
	userpb "github.com/wujunhui99/agents_im_protocol/user/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func organizationResp(org *orgpb.Organization) *types.OrganizationResp {
	return &types.OrganizationResp{Code: string(apperror.CodeOK), Message: "ok", Data: toOrganization(org)}
}

func toOrganization(org *orgpb.Organization) types.Organization {
	if org == nil {
		return types.Organization{}
	}
	return types.Organization{
		OrgID:           publicOrInternal(org.GetPublicOrgId(), org.GetOrgId()),
		Name:            org.GetName(),
		Description:     org.GetDescription(),
		AvatarMediaID:   org.GetAvatarMediaId(),
		MaxMembers:      org.GetMaxMembers(),
		MemberCount:     org.GetMemberCount(),
		CurrentUserRole: org.GetCurrentUserRole(),
		InviteCode:      org.GetInviteCode(),
		CreatedBy:       org.GetCreatedBy(),
		CreatedAt:       org.GetCreatedAt(),
		UpdatedAt:       org.GetUpdatedAt(),
		Status:          org.GetStatus(),
	}
}

func toOrganizationMember(member *orgpb.OrganizationMember) types.OrganizationMember {
	if member == nil {
		return types.OrganizationMember{}
	}
	return types.OrganizationMember{
		OrgID:         publicOrInternal(member.GetPublicOrgId(), member.GetOrgId()),
		AccountID:     publicOrInternal(member.GetPublicAccountId(), member.GetAccountId()),
		Role:          member.GetRole(),
		Status:        member.GetStatus(),
		JoinedAt:      member.GetJoinedAt(),
		DisplayName:   member.GetDisplayName(),
		Name:          member.GetName(),
		AvatarMediaID: member.GetAvatarMediaId(),
		AvatarURL:     member.GetAvatarUrl(),
		AccountKind:   member.GetAccountKind(),
	}
}

func organizationMemberResp(member types.OrganizationMember, alreadyMember bool) *types.OrganizationMemberResp {
	return &types.OrganizationMemberResp{
		Code:    string(apperror.CodeOK),
		Message: "ok",
		Data:    types.OrganizationMemberData{Member: member, AlreadyMember: alreadyMember},
	}
}

func publicOrInternal(public, internal string) string {
	if v := strings.TrimSpace(public); v != "" {
		return v
	}
	return strings.TrimSpace(internal)
}

func apiError(err error) error {
	if err == nil {
		return nil
	}
	if appErr := apperror.From(err); appErr.Code != apperror.CodeInternal || strings.HasPrefix(err.Error(), string(apperror.CodeInternal)+":") {
		return err
	}
	st, ok := status.FromError(err)
	if !ok {
		return err
	}
	switch st.Code() {
	case codes.InvalidArgument:
		return apperror.InvalidArgument(st.Message())
	case codes.Unauthenticated:
		return apperror.Unauthenticated(st.Message())
	case codes.PermissionDenied:
		return apperror.Forbidden(st.Message())
	case codes.NotFound:
		return apperror.NotFound(st.Message())
	case codes.AlreadyExists:
		return apperror.AlreadyExists(st.Message())
	case codes.FailedPrecondition:
		// 组织成员上限是独立错误码；org-rpc 用 FailedPrecondition + 前缀携带它，
		// 避免改变其它域 FailedPrecondition 的语义。
		const prefix = "ORG_MEMBER_LIMIT_REACHED: "
		if strings.HasPrefix(st.Message(), prefix) {
			return apperror.OrgMemberLimitReached(strings.TrimPrefix(st.Message(), prefix))
		}
		return apperror.InvalidArgument(st.Message())
	case codes.ResourceExhausted:
		return apperror.RateLimited(st.Message())
	case codes.Unavailable:
		return apperror.ServiceUnavailable(st.Message())
	default:
		return apperror.Internal("internal server error")
	}
}

// hydrateOrganizationCreators 把 created_by 的内部 account_id 换成 public id；
// 缺失资料时保留内部 id（旧数据/已注销账号降级，不阻断响应）。
func hydrateOrganizationCreators(ctx context.Context, svcCtx *svc.ServiceContext, orgs []*orgpb.Organization) error {
	ids := make([]string, 0, len(orgs))
	for _, org := range orgs {
		if org != nil && strings.TrimSpace(org.GetCreatedBy()) != "" {
			ids = append(ids, strings.TrimSpace(org.GetCreatedBy()))
		}
	}
	profiles, err := fetchProfiles(ctx, svcCtx, ids)
	if err != nil {
		return err
	}
	for _, org := range orgs {
		if org == nil {
			continue
		}
		if profile, ok := profiles[strings.TrimSpace(org.GetCreatedBy())]; ok {
			if public := strings.TrimSpace(profile.GetPublicUserId()); public != "" {
				org.CreatedBy = public
			}
		}
	}
	return nil
}

// hydrateMembers 批量补全组织成员资料（display_name/name/avatar）；RPC 已带
// public_account_id/account_kind，资料缺失时保留这些字段，不阻断列表。
func hydrateMembers(ctx context.Context, svcCtx *svc.ServiceContext, members []*orgpb.OrganizationMember) ([]types.OrganizationMember, error) {
	ids := make([]string, 0, len(members))
	for _, member := range members {
		if member != nil && strings.TrimSpace(member.GetAccountId()) != "" {
			ids = append(ids, strings.TrimSpace(member.GetAccountId()))
		}
	}
	profiles, err := fetchProfiles(ctx, svcCtx, ids)
	if err != nil {
		return nil, err
	}
	items := make([]types.OrganizationMember, len(members))
	for i, member := range members {
		item := toOrganizationMember(member)
		if member != nil {
			if profile, ok := profiles[strings.TrimSpace(member.GetAccountId())]; ok {
				applyOrganizationMemberProfile(&item, profile)
			}
		}
		items[i] = item
	}
	return items, nil
}

func fetchProfiles(ctx context.Context, svcCtx *svc.ServiceContext, accountIDs []string) (map[string]*userpb.UserEntity, error) {
	ids := make([]string, 0, len(accountIDs))
	seen := make(map[string]struct{}, len(accountIDs))
	for _, id := range accountIDs {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		return nil, nil
	}
	resp, err := svcCtx.UserRPC.GetUsersByIDs(ctx, &userpb.GetUsersByIDsRequest{UserIds: ids})
	if err != nil {
		return nil, apiError(err)
	}
	profiles := make(map[string]*userpb.UserEntity, len(resp.GetUsers()))
	for _, user := range resp.GetUsers() {
		if id := user.GetUserId(); id != "" {
			profiles[id] = user
		}
		if id := user.GetPublicUserId(); id != "" {
			profiles[id] = user
		}
	}
	return profiles, nil
}

func applyOrganizationMemberProfile(member *types.OrganizationMember, user *userpb.UserEntity) {
	if member == nil || user == nil {
		return
	}
	member.DisplayName = humanReadableName(user)
	member.Name = user.GetName()
	member.AvatarMediaID = publicOrInternal(user.GetPublicAvatarMediaId(), user.GetAvatarMediaId())
	member.AvatarURL = user.GetAvatarUrl()
	if public := strings.TrimSpace(user.GetPublicUserId()); public != "" {
		member.AccountID = public
	}
	if member.AccountKind == "" {
		if user.GetAccountType() == "agent" {
			member.AccountKind = "agent"
		} else {
			member.AccountKind = "human"
		}
	}
}

func humanReadableName(user *userpb.UserEntity) string {
	for _, value := range []string{user.GetDisplayName(), user.GetName()} {
		if s := strings.TrimSpace(value); s != "" {
			return s
		}
	}
	return strings.TrimSpace(user.GetUserId())
}
