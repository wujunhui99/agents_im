package logic

import (
	"context"
	"time"

	"github.com/wujunhui99/agents_im/service/social/rpc/internal/friends/model"
	"github.com/wujunhui99/agents_im/service/social/rpc/internal/friends/svc"
	friends "github.com/wujunhui99/agents_im_protocol/friends/v1"
)

// toFriendship 把一条 friendships 行转为 rpc Friendship，并用一次批量查询补齐
// PublicUserId/PublicFriendId（issue #704）。
// 跨域好友资料（FriendProfile）由 api(BFF) 聚合 user-rpc 补全，rpc 不再返回。
func toFriendship(ctx context.Context, svcCtx *svc.ServiceContext, row *model.Friendships) (*friends.Friendship, error) {
	if row == nil {
		return nil, nil
	}
	publicUsers, err := accountPublicIDs(ctx, svcCtx, []string{row.AccountId, row.FriendAccountId})
	if err != nil {
		return nil, err
	}
	return friendshipFromRow(row, publicUsers), nil
}

// friendshipsFromRows 批量转换列表，一次 directory 查询覆盖所有涉及的账号。
func friendshipsFromRows(ctx context.Context, svcCtx *svc.ServiceContext, rows []*model.Friendships) ([]*friends.Friendship, error) {
	accountIDs := make([]string, 0, len(rows)*2)
	for _, row := range rows {
		accountIDs = append(accountIDs, row.AccountId, row.FriendAccountId)
	}
	publicUsers, err := accountPublicIDs(ctx, svcCtx, accountIDs)
	if err != nil {
		return nil, err
	}
	items := make([]*friends.Friendship, 0, len(rows))
	for _, row := range rows {
		items = append(items, friendshipFromRow(row, publicUsers))
	}
	return items, nil
}

// friendshipFromRow 用已解析的 public 映射构造 Friendship 视图。
func friendshipFromRow(row *model.Friendships, publicUsers map[string]string) *friends.Friendship {
	return friendshipView(
		row.AccountId,
		row.FriendAccountId,
		publicIDOrInternal(publicUsers, row.AccountId),
		publicIDOrInternal(publicUsers, row.FriendAccountId),
		row.Status,
		row.CreatedAt,
		row.UpdatedAt,
	)
}

// friendshipView 构造一条 Friendship 视图。内部 id 与公共 id 同时返回：
// UserId/FriendId 是内部值，Public* 是对外值（BFF 优先使用）。
func friendshipView(userID, friendID, publicUserID, publicFriendID string, status int64, createdAt, updatedAt time.Time) *friends.Friendship {
	return &friends.Friendship{
		UserId:         userID,
		FriendId:       friendID,
		PublicUserId:   publicUserID,
		PublicFriendId: publicFriendID,
		Status:         statusToString(status),
		IsFriend:       status == model.FriendshipStatusAccepted,
		CreatedAt:      formatTime(createdAt),
		UpdatedAt:      formatTime(updatedAt),
	}
}

// noneFriendship 构造一条逻辑“无关系”视图（GetFriendship 未命中任何行时返回）。
func noneFriendship(userID, friendID, publicUserID, publicFriendID string) *friends.Friendship {
	return &friends.Friendship{
		UserId:         userID,
		FriendId:       friendID,
		PublicUserId:   publicUserID,
		PublicFriendId: publicFriendID,
		Status:         friendshipStatusNone,
		IsFriend:       false,
	}
}

func formatTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}
