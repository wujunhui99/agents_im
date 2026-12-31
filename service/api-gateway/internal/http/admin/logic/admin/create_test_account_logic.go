// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.1

package admin

import (
	"context"
	"strings"
	"time"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/rpcerror"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/admin/svc"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/http/admin/types"
	userpb "github.com/wujunhui99/agents_im_protocol/user/v1"

	"github.com/zeromicro/go-zero/core/logx"
)

// rfc3339FromUnixMilli 把 user-rpc 的 UnixMilli 时间戳渲染成对外 RFC3339(UTC) 串；0 → 空串
// （与旧 user-rpc formatTime 的零值行为一致，AdminUser.CreatedAt/UpdatedAt 仍是 string）。
func rfc3339FromUnixMilli(ms int64) string {
	if ms == 0 {
		return ""
	}
	return time.UnixMilli(ms).UTC().Format(time.RFC3339)
}

type CreateTestAccountLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewCreateTestAccountLogic(ctx context.Context, svcCtx *svc.ServiceContext) *CreateTestAccountLogic {
	return &CreateTestAccountLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

// CreateTestAccount BFF 编排创建测试账户：user-rpc CreateTestAccount 建号
// （account_type=test；幂等，已存在的 test 账户直接返回）。人类密码登录已移除
// (#729)，这里不再创建/重置密码凭据；测试账户需使用可收信的邮箱走邮箱验证码登录。
// email 是唯一标识（issue #704）：裸名称（无 "@"）补成 "<name>@test.local"；为空时
// 由 displayName 让 user-rpc 合成 "<name>@test.local"。裸名称合成的 @test.local
// 地址无法收信，仅作数据种子；响应一律带 public user id（hum_...）。
func (l *CreateTestAccountLogic) CreateTestAccount(req *types.AdminTestAccountCreateReq) (*types.AdminTestAccountCreateResp, error) {
	email := normalizeTestAccountEmail(req.Email)
	if email == "" && strings.TrimSpace(req.DisplayName) == "" {
		return nil, apperror.InvalidArgument("email or displayName is required")
	}

	created, err := l.svcCtx.UserRPC.CreateTestAccount(l.ctx, &userpb.CreateTestAccountRequest{
		Email:       email,
		DisplayName: req.DisplayName,
	})
	if err != nil {
		return nil, rpcerror.FromStatus(err)
	}
	user := created.GetUser()

	return &types.AdminTestAccountCreateResp{
		Code:    codeOK,
		Message: messageOK,
		Data: types.AdminTestAccountData{
			User: types.AdminUser{
				UserID:        publicOrInternal(user.GetPublicUserId(), user.GetUserId()),
				AccountID:     publicOrInternal(user.GetPublicUserId(), user.GetUserId()),
				Email:         user.GetEmail(),
				DisplayName:   user.GetDisplayName(),
				Name:          user.GetName(),
				Gender:        user.GetGender(),
				BirthDate:     user.GetBirthDate(),
				Region:        user.GetRegion(),
				AccountType:   user.GetAccountType(),
				AvatarMediaID: publicOrInternal(user.GetPublicAvatarMediaId(), user.GetAvatarMediaId()),
				AvatarURL:     user.GetAvatarUrl(),
				CreatedAt:     rfc3339FromUnixMilli(user.GetCreatedAt()),
				UpdatedAt:     rfc3339FromUnixMilli(user.GetUpdatedAt()),
			},
			AlreadyExisted: created.GetAlreadyExists(),
		},
	}, nil
}

// normalizeTestAccountEmail 把 admin 输入的测试账号标识收敛成 email：
// 已带 "@" 的原样（trim/lower）；裸名称补 "<name>@test.local"；空串返回空串。
func normalizeTestAccountEmail(raw string) string {
	email := strings.ToLower(strings.TrimSpace(raw))
	if email == "" || strings.Contains(email, "@") {
		return email
	}
	return email + "@test.local"
}
