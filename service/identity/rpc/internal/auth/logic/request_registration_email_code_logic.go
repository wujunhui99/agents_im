package logic

import (
	"context"

	"github.com/wujunhui99/agents_im/pkg/rpcerror"
	"github.com/wujunhui99/agents_im/service/identity/accountpolicy"
	"github.com/wujunhui99/agents_im/service/identity/rpc/internal/auth/svc"
	auth "github.com/wujunhui99/agents_im_protocol/auth/v1"

	"github.com/zeromicro/go-zero/core/logx"
)

type RequestRegistrationEmailCodeLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
	logx.Logger
}

func NewRequestRegistrationEmailCodeLogic(ctx context.Context, svcCtx *svc.ServiceContext) *RequestRegistrationEmailCodeLogic {
	return &RequestRegistrationEmailCodeLogic{
		ctx:    ctx,
		svcCtx: svcCtx,
		Logger: logx.WithContext(ctx),
	}
}

func (l *RequestRegistrationEmailCodeLogic) RequestRegistrationEmailCode(in *auth.RegistrationEmailCodeRequest) (*auth.RegistrationEmailCodeResponse, error) {
	email, err := normalizeEmail(in.GetEmail())
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	// 新建人类账号会被拒绝的域提前拒绝发码，避免发送永远无法完成注册的验证码。
	if err := accountpolicy.ValidateHumanRegistrationEmail(email); err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	expireMinutes, _, err := sendEmailCode(l.ctx, l.svcCtx, humanRegisterEmailCode, email, true)
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	return &auth.RegistrationEmailCodeResponse{
		Email:         email,
		ExpireMinutes: int32(expireMinutes),
	}, nil
}
