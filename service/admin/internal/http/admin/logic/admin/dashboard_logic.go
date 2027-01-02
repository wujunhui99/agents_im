// Code scaffolded by goctl. Safe to edit.
// goctl 1.10.1

package admin

import (
	"context"
	"time"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/rpcerror"
	"github.com/wujunhui99/agents_im/service/admin/internal/http/admin/svc"
	"github.com/wujunhui99/agents_im/service/admin/internal/http/admin/types"
	adminpb "github.com/wujunhui99/agents_im_protocol/admin/v1"

	"github.com/zeromicro/go-zero/core/logx"
)

type DashboardLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewDashboardLogic(ctx context.Context, svcCtx *svc.ServiceContext) *DashboardLogic {
	return &DashboardLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *DashboardLogic) Dashboard(req *types.AdminDashboardReq) (resp *types.AdminDashboardResp, err error) {
	out, err := l.svcCtx.AdminRPC.GetDashboard(l.ctx, &adminpb.DashboardRequest{Limit: int32(req.Limit)})
	if err != nil {
		return nil, rpcerror.FromStatus(err)
	}
	data := adminDashboardData(out)
	if l.svcCtx.SignupMetrics == nil {
		l.Errorf("admin dashboard: signup metrics store is not configured")
		return nil, apperror.ServiceUnavailable("signup metrics are not configured")
	}
	days := normalizeFunnelWindow(req.Days)
	until := time.Now().UTC()
	since := until.Add(-time.Duration(days) * 24 * time.Hour)
	funnelRows, err := l.svcCtx.SignupMetrics.ActivationFunnel(l.ctx, since, until)
	if err != nil {
		l.Errorf("admin dashboard: load activation funnel: %v", err)
		return nil, apperror.ServiceUnavailable("activation funnel is unavailable")
	}
	data.ActivationFunnel = adminActivationFunnel(days, since, funnelRows)
	return &types.AdminDashboardResp{Code: codeOK, Message: messageOK, Data: data}, nil
}
