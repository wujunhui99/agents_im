package logic

import (
	"context"

	momentmodel "github.com/wujunhui99/agents_im/service/social/rpc/internal/moments/model"
	"github.com/wujunhui99/agents_im/service/social/rpc/internal/moments/svc"
	"github.com/wujunhui99/agents_im/service/social/rpc/momentspb"
)

// momentExtras 是单页动态的批量聚合结果，避免逐条 N+1 查询。
type momentExtras struct {
	media        []*momentmodel.MomentMedia
	comments     []*momentmodel.MomentComment
	likeCount    int32
	commentCount int32
	liked        bool
}

// assembleMomentViews 把动态行 + 批量聚合结果组装成 RPC 视图，并批量补齐
// public_id（作者 hum_、图片 med_、评论作者 hum_）。缺公共 id 时退回内部 id。
func assembleMomentViews(ctx context.Context, svcCtx *svc.ServiceContext, rows []*momentmodel.Moment, extras map[int64]momentExtras) ([]*momentspb.Moment, error) {
	if len(rows) == 0 {
		return []*momentspb.Moment{}, nil
	}
	accountIDs := make([]string, 0, len(rows)*2)
	mediaIDs := make([]int64, 0, len(rows)*9)
	for _, row := range rows {
		accountIDs = append(accountIDs, row.AuthorId)
		for _, item := range extras[row.Id].media {
			mediaIDs = append(mediaIDs, item.MediaId)
		}
		for _, comment := range extras[row.Id].comments {
			accountIDs = append(accountIDs, comment.AuthorId)
		}
	}
	publicAccounts, err := accountPublicIDs(ctx, svcCtx, accountIDs)
	if err != nil {
		return nil, err
	}
	publicMedia, err := mediaPublicIDs(ctx, svcCtx, mediaIDs)
	if err != nil {
		return nil, err
	}

	views := make([]*momentspb.Moment, 0, len(rows))
	for _, row := range rows {
		extra := extras[row.Id]
		view := &momentspb.Moment{
			MomentId:       row.PublicId,
			AuthorId:       row.AuthorId,
			PublicAuthorId: publicIDOrInternal(publicAccounts, row.AuthorId),
			Content:        row.Content,
			Visibility:     visibilityToString(row.Visibility),
			LikeCount:      extra.likeCount,
			CommentCount:   extra.commentCount,
			LikedByMe:      extra.liked,
			CreatedAt:      formatTime(row.CreatedAt),
			UpdatedAt:      formatTime(row.UpdatedAt),
		}
		for _, item := range extra.media {
			if public := publicMedia[item.MediaId]; public != "" {
				view.MediaIds = append(view.MediaIds, public)
			}
		}
		for _, comment := range extra.comments {
			view.Comments = append(view.Comments, &momentspb.MomentComment{
				CommentId:      comment.PublicId,
				AuthorId:       comment.AuthorId,
				PublicAuthorId: publicIDOrInternal(publicAccounts, comment.AuthorId),
				Content:        comment.Content,
				CreatedAt:      formatTime(comment.CreatedAt),
			})
		}
		views = append(views, view)
	}
	return views, nil
}

// loadMomentExtras 批量加载一页动态的图片/评论/点赞/评论数，按 moment_id 分桶。
func loadMomentExtras(ctx context.Context, svcCtx *svc.ServiceContext, momentIDs []int64, viewer string) (map[int64]momentExtras, error) {
	out := make(map[int64]momentExtras, len(momentIDs))
	if len(momentIDs) == 0 {
		return out, nil
	}
	media, err := svcCtx.MomentModel.ListMedia(ctx, momentIDs)
	if err != nil {
		return nil, err
	}
	comments, err := svcCtx.MomentModel.ListComments(ctx, momentIDs, maxCommentsPerMoment)
	if err != nil {
		return nil, err
	}
	likeCounts, err := svcCtx.MomentModel.LikeCounts(ctx, momentIDs)
	if err != nil {
		return nil, err
	}
	commentCounts, err := svcCtx.MomentModel.CommentCounts(ctx, momentIDs)
	if err != nil {
		return nil, err
	}
	liked, err := svcCtx.MomentModel.LikedBy(ctx, momentIDs, viewer)
	if err != nil {
		return nil, err
	}
	for _, id := range momentIDs {
		out[id] = momentExtras{
			likeCount:    likeCounts[id],
			commentCount: commentCounts[id],
			liked:        liked[id],
		}
	}
	for _, item := range media {
		extra := out[item.MomentId]
		extra.media = append(extra.media, item)
		out[item.MomentId] = extra
	}
	for _, comment := range comments {
		extra := out[comment.MomentId]
		extra.comments = append(extra.comments, comment)
		out[comment.MomentId] = extra
	}
	return out, nil
}

// loadMomentViews 读取若干动态并组装成完整视图（Create/Get 用）。
func loadMomentViews(ctx context.Context, svcCtx *svc.ServiceContext, rows []*momentmodel.Moment, viewer string) ([]*momentspb.Moment, error) {
	ids := make([]int64, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.Id)
	}
	extras, err := loadMomentExtras(ctx, svcCtx, ids, viewer)
	if err != nil {
		return nil, err
	}
	return assembleMomentViews(ctx, svcCtx, rows, extras)
}
