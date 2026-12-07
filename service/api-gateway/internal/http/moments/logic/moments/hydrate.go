package moments

import (
	"context"
	"fmt"
	"strings"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/moments/svc"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/moments/types"
	"github.com/wujunhui99/agents_im/service/resource/rpc/mediaclient"
	"github.com/wujunhui99/agents_im/service/social/rpc/momentspb"
	userpb "github.com/wujunhui99/agents_im_protocol/user/v1"
)

// 本文件是「朋友动态」BFF 的跨域聚合：user-rpc 补作者资料、resource-rpc 签发图片 URL，
// 并把发布前的图片归属校验放在这里（social-rpc 的 moments 不跨域调用其它 rpc）。

// hydrateMoments 批量补全一页动态的作者/评论者资料与图片 presigned URL。
func hydrateMoments(ctx context.Context, svcCtx *svc.ServiceContext, items []*momentspb.Moment) (*hydration, error) {
	accountIDs := make([]string, 0, len(items)*2)
	mediaIDs := make([]string, 0, len(items)*4)
	for _, item := range items {
		if id := strings.TrimSpace(item.GetAuthorId()); id != "" {
			accountIDs = append(accountIDs, id)
		}
		mediaIDs = append(mediaIDs, item.GetMediaIds()...)
		for _, comment := range item.GetComments() {
			if id := strings.TrimSpace(comment.GetAuthorId()); id != "" {
				accountIDs = append(accountIDs, id)
			}
		}
	}
	profiles, err := fetchProfiles(ctx, svcCtx, accountIDs)
	if err != nil {
		return nil, err
	}
	media, err := presignMedia(ctx, svcCtx, mediaIDs)
	if err != nil {
		return nil, err
	}
	return &hydration{profiles: profiles, media: media}, nil
}

// fetchProfiles 批量取用户资料（内部 account_id 入参），按内部 id 与公共 id 双索引。
func fetchProfiles(ctx context.Context, svcCtx *svc.ServiceContext, userIDs []string) (map[string]*userpb.UserEntity, error) {
	if len(userIDs) == 0 {
		return map[string]*userpb.UserEntity{}, nil
	}
	resp, err := svcCtx.UserRPC.GetUsersByIDs(ctx, &userpb.GetUsersByIDsRequest{UserIds: userIDs})
	if err != nil {
		return nil, apiError(err)
	}
	profiles := make(map[string]*userpb.UserEntity, len(resp.GetUsers())*2)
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

// presignMedia 批量签发图片 GET URL，按 med_ 公共 id（同时兼容内部 id 键）索引。
func presignMedia(ctx context.Context, svcCtx *svc.ServiceContext, mediaIDs []string) (map[string]mediaAsset, error) {
	out := make(map[string]mediaAsset, len(mediaIDs))
	unique := make([]string, 0, len(mediaIDs))
	seen := make(map[string]struct{}, len(mediaIDs))
	for _, id := range mediaIDs {
		trimmed := strings.TrimSpace(id)
		if trimmed == "" {
			continue
		}
		if _, ok := seen[trimmed]; ok {
			continue
		}
		seen[trimmed] = struct{}{}
		unique = append(unique, trimmed)
	}
	if len(unique) == 0 {
		return out, nil
	}
	resp, err := svcCtx.ResourceRPC.GetDownloadURLs(ctx, &mediaclient.GetDownloadURLsRequest{MediaIds: unique})
	if err != nil {
		return nil, apiError(err)
	}
	for _, item := range resp.GetUrls() {
		asset := mediaAsset{url: item.GetDownloadUrl(), expiresAt: item.GetExpiresAt()}
		for _, key := range []string{item.GetPublicMediaId(), item.GetMediaId()} {
			if key != "" {
				out[key] = asset
			}
		}
	}
	return out, nil
}

// validateMomentMedia 发布前校验图片：必须存在、ready、是图片用途，且属于发布者本人。
// 直接在 BFF 判定归属，避免把他人媒体挂到自己的动态上绕过 media 下载授权。
func validateMomentMedia(ctx context.Context, svcCtx *svc.ServiceContext, viewer string, mediaIDs []string) error {
	for _, mediaID := range mediaIDs {
		trimmed := strings.TrimSpace(mediaID)
		if trimmed == "" {
			return apperror.InvalidArgumentField("media_id is required", "media_ids")
		}
		meta, err := svcCtx.ResourceRPC.GetMedia(ctx, &mediaclient.GetMediaRequest{MediaId: trimmed})
		if err != nil {
			return apiError(err)
		}
		if meta.GetStatus() != "ready" {
			return apperror.InvalidArgumentField("image upload is not complete", "media_ids")
		}
		if meta.GetPurpose() != "message_image" {
			return apperror.InvalidArgumentField("media must be an image upload", "media_ids")
		}
		if contentType := meta.GetContentType(); !strings.HasPrefix(contentType, "image/") {
			return apperror.InvalidArgumentField("media must be an image", "media_ids")
		}
		if owner := strings.TrimSpace(meta.GetOwnerUserId()); owner != "" && owner != viewer {
			return apperror.Forbidden(fmt.Sprintf("media %s does not belong to the current user", trimmed))
		}
	}
	return nil
}

// hydrateAuthor 为单条评论补作者资料（评论接口返回单个 comment 时用）。
func hydrateAuthor(ctx context.Context, svcCtx *svc.ServiceContext, internal, public string) (types.MomentAuthor, error) {
	profiles, err := fetchProfiles(ctx, svcCtx, []string{internal})
	if err != nil {
		return types.MomentAuthor{}, err
	}
	h := &hydration{profiles: profiles}
	return h.author(internal, public), nil
}
