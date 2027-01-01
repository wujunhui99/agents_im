package logic

import (
	"context"
	"strings"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	sharemodel "github.com/wujunhui99/agents_im/pkg/model"
	"github.com/wujunhui99/agents_im/pkg/rpcerror"
	"github.com/wujunhui99/agents_im/service/auth/internal/rpc/user/svc"
	userpb "github.com/wujunhui99/agents_im_protocol/user/v1"

	"github.com/zeromicro/go-zero/core/logx"
)

const (
	defaultSearchAccountsLimit = 20
	maxSearchAccountsLimit     = 100
)

type SearchAccountsLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
	logx.Logger
}

func NewSearchAccountsLogic(ctx context.Context, svcCtx *svc.ServiceContext) *SearchAccountsLogic {
	return &SearchAccountsLogic{
		ctx:    ctx,
		svcCtx: svcCtx,
		Logger: logx.WithContext(ctx),
	}
}

// SearchAccounts 按 query 模糊搜账号（管理后台跨域只读，经 user 域）。
func (l *SearchAccountsLogic) SearchAccounts(in *userpb.SearchAccountsRequest) (*userpb.SearchAccountsResponse, error) {
	accountType, err := searchAccountTypeDB(in.GetAccountType())
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	rows, err := l.svcCtx.Accounts.SearchAccountProfiles(l.ctx, in.GetQuery(), accountType, normalizeSearchLimit(int(in.GetLimit())))
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}

	users := make([]*userpb.UserEntity, 0, len(rows))
	for _, ap := range rows {
		users = append(users, toUserEntity(ap))
	}
	return &userpb.SearchAccountsResponse{Users: users}, nil
}

// searchAccountTypeDB 把搜索筛选的 transport account_type 归一成 accounts.account_type
// 的 DB smallint；空字符串表示不筛选（返回 nil）。非法值显式报错，不退回全量结果。
func searchAccountTypeDB(raw string) (*int64, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	accountType, ok := sharemodel.NormalizeAccountType(raw)
	if !ok {
		return nil, apperror.InvalidArgument("account_type is invalid")
	}
	dbValue, ok := sharemodel.AccountTypeDBValue(accountType)
	if !ok {
		return nil, apperror.InvalidArgument("account_type is invalid")
	}
	return &dbValue, nil
}

// normalizeSearchLimit 复刻 internal/repository.normalizeAdminLimit（默认 20，上限 100）。
func normalizeSearchLimit(limit int) int {
	if limit <= 0 {
		return defaultSearchAccountsLimit
	}
	if limit > maxSearchAccountsLimit {
		return maxSearchAccountsLimit
	}
	return limit
}
