package logic

import (
	"context"
	"errors"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/idgen"
	"github.com/wujunhui99/agents_im/pkg/publicid"
	"github.com/wujunhui99/agents_im/pkg/rpcerror"
	"github.com/wujunhui99/agents_im/service/identity/rpc/internal/user/model"
	"github.com/wujunhui99/agents_im/service/identity/rpc/internal/user/svc"
	userpb "github.com/wujunhui99/agents_im_protocol/user/v1"

	"github.com/zeromicro/go-zero/core/logx"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

type CreateTestAccountLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
	logx.Logger
}

func NewCreateTestAccountLogic(ctx context.Context, svcCtx *svc.ServiceContext) *CreateTestAccountLogic {
	return &CreateTestAccountLogic{
		ctx:    ctx,
		svcCtx: svcCtx,
		Logger: logx.WithContext(ctx),
	}
}

// CreateTestAccount 创建管理后台用的测试账户（account_type=test）。
// 只建 accounts+profiles；登录凭据是 auth 域数据，由 admin-api BFF 编排调用
// auth 域 EnsureTestCredential 写入。
// email 是唯一标识：为空时由 display_name 生成 "<slug>@test.local"。
// 幂等：email 已存在且为 test 账户时返回该账户（already_exists=true），便于
// BFF 在「建号成功但设凭据失败」后重试，也支撑同邮箱重复创建 = 重置密码的语义。
func (l *CreateTestAccountLogic) CreateTestAccount(in *userpb.CreateTestAccountRequest) (*userpb.CreateTestAccountResponse, error) {
	displayName := in.GetDisplayName()
	email := in.GetEmail()
	if email == "" {
		generated, err := syntheticTestEmail(displayName)
		if err != nil {
			return nil, rpcerror.ToStatus(err)
		}
		email = generated
	}
	normalizedEmail, err := normalizeAccountEmail(email)
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	displayName, name, err := resolveNames(displayName, "", accountEmailPrefix(normalizedEmail))
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}

	if existing, err := l.svcCtx.Accounts.FindAccountProfileByEmail(l.ctx, normalizedEmail); err == nil {
		if existing.AccountType != model.AccountTypeTest {
			return nil, rpcerror.ToStatus(apperror.AlreadyExists("email already exists as non-test account"))
		}
		return &userpb.CreateTestAccountResponse{User: toUserEntity(existing), AlreadyExists: true}, nil
	} else if !errors.Is(err, model.ErrNotFound) {
		return nil, rpcerror.ToStatus(err)
	}

	accountID, err := idgen.NewAccountString(facetForAccountType(model.AccountTypeTest))
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	publicID, err := publicid.New(publicid.KindHum)
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}

	// 事务边界在 Logic 层：accounts + profiles 两行要么全成、要么全败。
	var created *model.AccountProfile
	err = l.svcCtx.Accounts.Transact(l.ctx, func(ctx context.Context, session sqlx.Session) error {
		accounts := l.svcCtx.Accounts.WithSession(session)
		profiles := l.svcCtx.Profiles.WithSession(session)

		if _, err := accounts.InsertAccount(ctx, &model.Accounts{
			AccountId:       accountID,
			PublicId:        publicID,
			AccountType:     model.AccountTypeTest,
			EmailNormalized: normalizedEmail,
		}); err != nil {
			return err
		}
		if err := profiles.InsertProfile(ctx, model.ProfileInsert{
			AccountID:   accountID,
			DisplayName: displayName,
			Name:        name,
			Gender:      model.GenderUnknown,
		}); err != nil {
			return err
		}
		ap, err := accounts.FindAccountProfileByID(ctx, accountID)
		if err != nil {
			return err
		}
		created = ap
		return nil
	})
	if err != nil {
		return nil, rpcerror.ToStatus(mapAccountWriteError(err))
	}

	return &userpb.CreateTestAccountResponse{User: toUserEntity(created)}, nil
}
