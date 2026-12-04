package logic

import (
	"context"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/rpcerror"
	"github.com/wujunhui99/agents_im/service/identity/rpc/internal/user/model"
	"github.com/wujunhui99/agents_im/service/identity/rpc/internal/user/svc"
	userpb "github.com/wujunhui99/agents_im_protocol/user/v1"

	"github.com/zeromicro/go-zero/core/logx"
)

type UpdateUserAvatarLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
	logx.Logger
}

func NewUpdateUserAvatarLogic(ctx context.Context, svcCtx *svc.ServiceContext) *UpdateUserAvatarLogic {
	return &UpdateUserAvatarLogic{
		ctx:    ctx,
		svcCtx: svcCtx,
		Logger: logx.WithContext(ctx),
	}
}

func (l *UpdateUserAvatarLogic) UpdateUserAvatar(in *userpb.UpdateUserAvatarRequest) (*userpb.UserResponse, error) {
	// 校验头像 media 存在/归属/类型（media 域，经 media-rpc，#533）。校验器已返回 gRPC status，
	// 直接透传，勿再经 rpcerror.ToStatus（会把 InvalidArgument/NotFound 等折成 Internal）。
	userID, err := resolveUserRef(l.ctx, l.svcCtx, in.GetUserId())
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	if userID == "" {
		return nil, rpcerror.ToStatus(apperror.InvalidArgument("user_id is required"))
	}
	mediaID, err := resolveMediaRef(l.ctx, l.svcCtx, in.GetAvatarMediaId())
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	if mediaID == "" {
		return nil, rpcerror.ToStatus(apperror.InvalidArgument("media_id is required"))
	}
	if err := l.svcCtx.AvatarValidator.ValidateAvatarMedia(l.ctx, userID, mediaID); err != nil {
		return nil, err
	}
	// wire 是十进制串、DB 是 bigint(#550):转成 int64 落库;URL 仍用十进制串渲染。
	avatarMediaID, err := model.ParseAvatarMediaID(mediaID)
	if err != nil {
		return nil, rpcerror.ToStatus(apperror.InvalidArgument("avatar_media_id must be a decimal media id"))
	}

	if err := l.svcCtx.Profiles.UpdateAvatar(l.ctx, userID, avatarMediaID, DurableAvatarURL(mediaID)); err != nil {
		return nil, rpcerror.ToStatus(mapReadError(err))
	}
	ap, err := l.svcCtx.Accounts.FindAccountProfileByID(l.ctx, userID)
	if err != nil {
		return nil, rpcerror.ToStatus(mapReadError(err))
	}
	return toUserResponse(ap), nil
}
