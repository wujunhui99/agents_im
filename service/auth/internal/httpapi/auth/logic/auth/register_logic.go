// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.1

package auth

import (
	"context"
	"strings"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/service/auth/internal/httpapi/auth/svc"
	"github.com/wujunhui99/agents_im/service/auth/internal/httpapi/auth/types"
	"github.com/wujunhui99/agents_im/service/auth/internal/signupattr"
	authpb "github.com/wujunhui99/agents_im_protocol/auth/v1"

	"github.com/zeromicro/go-zero/core/logx"
)

type RegisterLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewRegisterLogic(ctx context.Context, svcCtx *svc.ServiceContext) *RegisterLogic {
	return &RegisterLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *RegisterLogic) Register(req *types.RegisterReq) (resp *types.AuthResp, err error) {
	// identifier 已废弃：明确 400；email 是唯一账号标识。
	if strings.TrimSpace(req.Identifier) != "" {
		return nil, apperror.InvalidArgument("identifier is no longer supported; use email")
	}
	if strings.TrimSpace(req.Email) == "" {
		return nil, apperror.InvalidArgument("email is required")
	}
	// Attribution travels to the auth RPC service as internal gRPC metadata and
	// is written atomically by user.v1.CreateUser with the new human account.
	attribution := signupattr.Attribution{
		SignupOrigin: req.SignupOrigin,
		UTMSource:    req.UTMSource,
		UTMMedium:    req.UTMMedium,
		UTMCampaign:  req.UTMCampaign,
		UTMContent:   req.UTMContent,
		UTMTerm:      req.UTMTerm,
		Referrer:     req.Referrer,
	}.Normalize()
	ctx := signupattr.WithOutgoingMetadata(l.ctx, attribution)
	result, err := l.svcCtx.AuthRPC.Register(ctx, &authpb.RegisterRequest{
		Email:                 req.Email,
		EmailVerificationCode: req.EmailVerificationCode,
		DisplayName:           req.DisplayName,
		Name:                  req.Name,
		Gender:                req.Gender,
		BirthDate:             req.BirthDate,
		Region:                req.Region,
		Device:                req.Device,
		LoginIp:               clientIP(l.ctx),
	})
	if err != nil {
		return nil, apiError(err)
	}
	return authResp(result)
}
