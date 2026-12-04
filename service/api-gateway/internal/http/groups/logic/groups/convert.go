package groups

import (
	"strings"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/groups/types"
	groupspb "github.com/wujunhui99/agents_im_protocol/groups/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func groupResp(group *groupspb.Group) *types.GroupResp {
	return &types.GroupResp{Code: string(apperror.CodeOK), Message: "ok", Data: toGroup(group)}
}

func toGroup(group *groupspb.Group) types.Group {
	if group == nil {
		return types.Group{}
	}
	return types.Group{
		GroupID:         publicOrInternal(group.GetPublicGroupId(), group.GetGroupId()),
		OrgID:           publicOrInternal(group.GetPublicOrgId(), group.GetOrgId()),
		Name:            group.GetName(),
		Description:     group.GetDescription(),
		Announcement:    group.GetAnnouncement(),
		AvatarMediaID:   group.GetAvatarMediaId(),
		AvatarURL:       group.GetAvatarUrl(),
		CreatorUserID:   group.GetCreatorUserId(),
		CurrentUserRole: group.GetCurrentUserRole(),
		CreatedAt:       group.GetCreatedAt(),
		UpdatedAt:       group.GetUpdatedAt(),
	}
}

// memberRespWith 用已补全资料的成员构造响应（资料由 BFF 聚合 user-rpc 得到）。
func memberRespWith(member types.GroupMember, alreadyMember bool) *types.MemberResp {
	return &types.MemberResp{Code: string(apperror.CodeOK), Message: "ok", Data: types.MemberData{Member: member, AlreadyMember: alreadyMember}}
}

func toGroupMember(member *groupspb.GroupMember) types.GroupMember {
	if member == nil {
		return types.GroupMember{}
	}
	return types.GroupMember{
		GroupID:       publicOrInternal(member.GetPublicGroupId(), member.GetGroupId()),
		UserID:        publicOrInternal(member.GetPublicUserId(), member.GetUserId()),
		Role:          member.GetRole(),
		State:         member.GetState(),
		JoinedAt:      member.GetJoinedAt(),
		LeftAt:        member.GetLeftAt(),
		DisplayName:   member.GetDisplayName(),
		Name:          member.GetName(),
		AvatarMediaID: member.GetAvatarMediaId(),
		AvatarURL:     member.GetAvatarUrl(),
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
	case codes.ResourceExhausted:
		return apperror.RateLimited(st.Message())
	case codes.Unavailable:
		return apperror.ServiceUnavailable(st.Message())
	default:
		return apperror.Internal("internal server error")
	}
}
