package moments

import (
	"strings"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/moments/types"
	"github.com/wujunhui99/agents_im/service/social/rpc/momentspb"
	userpb "github.com/wujunhui99/agents_im_protocol/user/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// mediaAsset 是批量 presigned 的结果，按 med_ 公共 id 索引。
type mediaAsset struct {
	url       string
	expiresAt int64
}

// hydration 是一次列表/单条请求内共享的聚合结果：作者资料 + 图片 URL。
type hydration struct {
	profiles map[string]*userpb.UserEntity
	media    map[string]mediaAsset
}

func (h *hydration) author(internal, public string) types.MomentAuthor {
	view := types.MomentAuthor{UserID: publicOrInternal(public, internal)}
	if h == nil {
		return view
	}
	profile := h.profiles[internal]
	if profile == nil {
		profile = h.profiles[public]
	}
	if profile == nil {
		return view
	}
	view.UserID = publicOrInternal(profile.GetPublicUserId(), publicOrInternal(public, internal))
	view.DisplayName = profile.GetDisplayName()
	view.Name = profile.GetName()
	view.AvatarMediaID = publicOrInternal(profile.GetPublicAvatarMediaId(), profile.GetAvatarMediaId())
	view.AvatarURL = profile.GetAvatarUrl()
	return view
}

// momentFromRPC 把 RPC 视图转换成 HTTP DTO：可见性/距离/删除权限都在这里定稿。
func momentFromRPC(item *momentspb.Moment, viewer string, h *hydration) types.Moment {
	if item == nil {
		return types.Moment{}
	}
	images := make([]types.MomentImage, 0, len(item.GetMediaIds()))
	for _, mediaID := range item.GetMediaIds() {
		asset := mediaAsset{}
		if h != nil {
			asset = h.media[mediaID]
		}
		images = append(images, types.MomentImage{
			MediaID:   mediaID,
			URL:       asset.url,
			ExpiresAt: asset.expiresAt,
		})
	}
	comments := make([]types.MomentComment, 0, len(item.GetComments()))
	for _, comment := range item.GetComments() {
		comments = append(comments, types.MomentComment{
			CommentID: comment.GetCommentId(),
			Author:    h.author(comment.GetAuthorId(), comment.GetPublicAuthorId()),
			Content:   comment.GetContent(),
			CreatedAt: comment.GetCreatedAt(),
		})
	}
	return types.Moment{
		MomentID:     item.GetMomentId(),
		Author:       h.author(item.GetAuthorId(), item.GetPublicAuthorId()),
		Content:      item.GetContent(),
		Visibility:   item.GetVisibility(),
		Images:       images,
		LikeCount:    item.GetLikeCount(),
		CommentCount: item.GetCommentCount(),
		Liked:        item.GetLikedByMe(),
		CanDelete:    strings.TrimSpace(item.GetAuthorId()) == viewer && viewer != "",
		Comments:     comments,
		CreatedAt:    item.GetCreatedAt(),
		UpdatedAt:    item.GetUpdatedAt(),
	}
}

func publicOrInternal(public, internal string) string {
	if value := strings.TrimSpace(public); value != "" {
		return value
	}
	return strings.TrimSpace(internal)
}

// apiError 把下游 gRPC status 映射回 apperror，保持与 friends/groups 域一致的
// {code,message} 输出。已是 apperror 的原样返回。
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
