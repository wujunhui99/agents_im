package logic

import (
	"context"
	"errors"
	"strings"

	"github.com/wujunhui99/agents_im/pkg/idgen"
	sharemodel "github.com/wujunhui99/agents_im/pkg/model"
	"github.com/wujunhui99/agents_im/pkg/publicid"
	"github.com/wujunhui99/agents_im/pkg/rpcerror"
	"github.com/wujunhui99/agents_im/service/auth/accountpolicy"
	"github.com/wujunhui99/agents_im/service/auth/internal/rpc/user/model"
	"github.com/wujunhui99/agents_im/service/auth/internal/rpc/user/svc"
	"github.com/wujunhui99/agents_im/service/auth/internal/signupattr"
	userpb "github.com/wujunhui99/agents_im_protocol/user/v1"

	"github.com/zeromicro/go-zero/core/logx"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

type CreateUserLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
	logx.Logger
}

func NewCreateUserLogic(ctx context.Context, svcCtx *svc.ServiceContext) *CreateUserLogic {
	return &CreateUserLogic{
		ctx:    ctx,
		svcCtx: svcCtx,
		Logger: logx.WithContext(ctx),
	}
}

func (l *CreateUserLogic) CreateUser(in *userpb.CreateUserRequest) (*userpb.UserResponse, error) {
	email, err := normalizeAccountEmail(in.GetEmail())
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	displayName, name, err := resolveNames(in.GetDisplayName(), in.GetName(), accountEmailPrefix(email))
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	gender, err := validateGender(in.GetGender())
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	region, err := validateRegion(in.GetRegion())
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	accountTypeDB, err := accountTypeToDB(in.GetAccountType())
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	// 人类账号创建的统一出口：拒绝我们自己的邮件域新建人类账号（#728）。
	// 登录路径不经过这里，因此已存在的账号仍可正常登录。
	if sharemodel.AccountKindForDB(accountTypeDB) == sharemodel.AccountKindHuman {
		if err := accountpolicy.ValidateHumanRegistrationEmail(email); err != nil {
			return nil, rpcerror.ToStatus(err)
		}
	}
	// First-touch attribution applies only to human accounts and is written in
	// the same transaction as accounts/profiles. Agent, admin bootstrap and
	// test-account creation never carry attribution metadata.
	attribution, hasAttribution := signupattr.FromContext(l.ctx)
	writeAttribution := hasAttribution && sharemodel.AccountKindForDB(accountTypeDB) == sharemodel.AccountKindHuman

	accountID, err := idgen.NewAccountString(facetForAccountType(accountTypeDB))
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	// 对外前缀由逻辑类型决定：Agent 用 agt_，人类（user/admin/test）用 hum_。
	publicIDKind := publicid.KindHum
	if sharemodel.AccountKindForDB(accountTypeDB) == sharemodel.AccountKindAgent {
		publicIDKind = publicid.KindAgt
	}
	publicID, err := publicid.New(publicIDKind)
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}

	// email_verified_at：auth 注册校验邮箱后带入（RFC3339，空=未验证）。落 accounts。
	emailVerifiedAt, err := parseEmailVerifiedAt(in.GetEmailVerifiedAt())
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}

	// 事务边界在 Logic 层：accounts + profiles 两行要么全成、要么全败。
	var created *model.AccountProfile
	err = l.svcCtx.Accounts.Transact(l.ctx, func(ctx context.Context, session sqlx.Session) error {
		accounts := l.svcCtx.Accounts.WithSession(session)
		profiles := l.svcCtx.Profiles.WithSession(session)
		agentProfiles := l.svcCtx.AgentProfiles.WithSession(session)

		if _, err := accounts.InsertAccount(ctx, &model.Accounts{
			AccountId:       accountID,
			PublicId:        publicID,
			AccountType:     accountTypeDB,
			EmailNormalized: email,
			EmailVerifiedAt: emailVerifiedAt,
		}); err != nil {
			return err
		}
		if writeAttribution {
			if l.svcCtx.SignupAttribution == nil {
				return errors.New("signup attribution store is not configured")
			}
			if err := l.svcCtx.SignupAttribution.Insert(ctx, session, accountID, attribution); err != nil {
				return err
			}
		}
		if err := profiles.InsertProfile(ctx, model.ProfileInsert{
			AccountID:   accountID,
			DisplayName: displayName,
			Name:        name,
			Gender:      genderToDB(gender),
			BirthDate:   strings.TrimSpace(in.GetBirthDate()),
			Region:      region,
		}); err != nil {
			return err
		}
		// Agent 专属资料与 accounts/profiles 同一事务落库；人类账号不写该表。
		if sharemodel.AccountKindForDB(accountTypeDB) == sharemodel.AccountKindAgent {
			if err := agentProfiles.UpsertAgentProfile(ctx, model.AgentProfileInsert{
				AccountID:    accountID,
				Description:  strings.TrimSpace(in.GetDescription()),
				Capabilities: in.GetCapabilities(),
				Model:        strings.TrimSpace(in.GetModel()),
				Metadata:     in.GetMetadata(),
			}); err != nil {
				return err
			}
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

	return toUserResponse(created), nil
}
