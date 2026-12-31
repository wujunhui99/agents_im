package logic

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/rpcerror"
	"github.com/wujunhui99/agents_im/service/identity/accountpolicy"
	"github.com/wujunhui99/agents_im/service/identity/rpc/internal/auth/model"
	"github.com/wujunhui99/agents_im/service/identity/rpc/internal/auth/svc"
	"github.com/wujunhui99/agents_im/service/identity/rpc/userclient"
	auth "github.com/wujunhui99/agents_im_protocol/auth/v1"

	"github.com/zeromicro/go-zero/core/logx"
)

type RegisterLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
	logx.Logger
}

func NewRegisterLogic(ctx context.Context, svcCtx *svc.ServiceContext) *RegisterLogic {
	return &RegisterLogic{
		ctx:    ctx,
		svcCtx: svcCtx,
		Logger: logx.WithContext(ctx),
	}
}

func (l *RegisterLogic) Register(in *auth.RegisterRequest) (*auth.AuthResponse, error) {
	if err := validatePassword(in.GetPassword()); err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	email, err := normalizeEmail(in.GetEmail())
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	if isSyntheticEmail(email) {
		return nil, rpcerror.ToStatus(apperror.InvalidArgument("email domain is reserved"))
	}
	if err := accountpolicy.ValidateHumanRegistrationEmail(email); err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	code := strings.TrimSpace(in.GetEmailVerificationCode())
	if code == "" {
		return nil, rpcerror.ToStatus(apperror.InvalidArgument("email verification code is required"))
	}

	// 邮箱占用检查前置于消费验证码：邮箱已注册时直接返回 AlreadyExists，
	// 不烧掉用户刚收到的验证码（否则重复注册第二次会误报 code invalid/expired）。
	if err := l.ensureEmailAvailable(email); err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	verifiedAt, err := consumeEmailCode(l.ctx, l.svcCtx, model.EmailVerificationPurposeRegister, email, code)
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}

	created, err := l.svcCtx.Users.CreateUser(l.ctx, &userclient.CreateUserRequest{
		Email:           email,
		EmailVerifiedAt: formatTime(verifiedAt),
		DisplayName:     in.GetDisplayName(),
		Name:            in.GetName(),
		Gender:          in.GetGender(),
		BirthDate:       in.GetBirthDate(),
		Region:          in.GetRegion(),
		// account_type 留空 = user（user 域默认）；auth 注册只建普通用户。
	})
	if err != nil {
		return nil, rpcerror.ToStatus(rpcerror.FromStatus(err))
	}
	user := created.GetUser()

	hash, err := hashPassword(in.GetPassword())
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	if err := l.svcCtx.Credentials.InsertCredential(l.ctx, user.GetUserId(), hash, passwordAlgoDBBcrypt); err != nil {
		return nil, rpcerror.ToStatus(err)
	}

	resp, err := issueToken(l.ctx, l.svcCtx, user, in.GetDevice(), in.GetLoginIp())
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	return resp, nil
}

// ensureEmailAvailable 注册前查邮箱是否已被现存账号占用。
func (l *RegisterLogic) ensureEmailAvailable(email string) error {
	exists, err := l.svcCtx.Credentials.EmailExists(l.ctx, email)
	if err != nil {
		return err
	}
	if exists {
		return apperror.AlreadyExists("email already exists")
	}
	return nil
}

// consumeEmailCode 校验并消费指定用途的邮箱验证码，返回验证完成时间。
// 人类注册（purpose=1）与 Agent 注册/重置（purpose=2/3）共用，但用 purpose
// 隔离，保证同一邮箱的人类/Agent 验证码互不影响。
func consumeEmailCode(ctx context.Context, svcCtx *svc.ServiceContext, purpose int64, email string, code string) (time.Time, error) {
	if err := validateVerificationCodeFormat(code); err != nil {
		return time.Time{}, err
	}
	now := time.Now().UTC()
	verification, err := svcCtx.EmailVerifications.Latest(ctx, purpose, email)
	if err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return time.Time{}, apperror.InvalidArgument("email verification code is invalid or expired")
		}
		return time.Time{}, err
	}
	if verification.ConsumedAt.Valid || !now.Before(verification.ExpiresAt) {
		return time.Time{}, apperror.InvalidArgument("email verification code is invalid or expired")
	}
	if verification.AttemptCount >= maxVerificationAttempts {
		return time.Time{}, apperror.RateLimited("email verification attempts exceeded")
	}
	if !verifyPassword(code, verification.CodeHash, verification.CodeHashAlgo) {
		attempts, err := svcCtx.EmailVerifications.IncrementAttempts(ctx, verification.Id, now)
		if err != nil {
			return time.Time{}, err
		}
		if attempts >= maxVerificationAttempts {
			return time.Time{}, apperror.RateLimited("email verification attempts exceeded")
		}
		return time.Time{}, apperror.InvalidArgument("email verification code is invalid or expired")
	}
	consumedAt, err := svcCtx.EmailVerifications.Consume(ctx, verification.Id, now)
	if err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return time.Time{}, apperror.InvalidArgument("email verification code is invalid or expired")
		}
		return time.Time{}, err
	}
	return consumedAt, nil
}
