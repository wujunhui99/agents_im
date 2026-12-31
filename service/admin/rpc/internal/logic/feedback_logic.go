package logic

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/model"
	"github.com/wujunhui99/agents_im/pkg/rpcerror"
	"github.com/wujunhui99/agents_im/service/admin/rpc/internal/feedbackstore"
	"github.com/wujunhui99/agents_im/service/admin/rpc/internal/svc"
	"github.com/wujunhui99/agents_im_protocol/admin/v1"

	"github.com/zeromicro/go-zero/core/logx"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

const adminFeedbackIDMaxLen = 128

// MCP feedback quota: at most 20 new feedback rows per Agent per natural day
// in Asia/Shanghai (UTC+8, no DST). Deduplicated replays do not count.
const mcpFeedbackDailyLimit = 20

var feedbackQuotaLocation = time.FixedZone("Asia/Shanghai", 8*60*60)

func mcpFeedbackDayStart(now time.Time) time.Time {
	local := now.In(feedbackQuotaLocation)
	return time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, feedbackQuotaLocation)
}

// ---- ListFeedback ----

type ListFeedbackLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
	logx.Logger
}

func NewListFeedbackLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ListFeedbackLogic {
	return &ListFeedbackLogic{ctx: ctx, svcCtx: svcCtx, Logger: logx.WithContext(ctx)}
}

func (l *ListFeedbackLogic) ListFeedback(in *admin.FeedbackListRequest) (*admin.FeedbackListResponse, error) {
	if l.svcCtx.Feedback == nil {
		return nil, rpcerror.ToStatus(apperror.Internal("feedback repository is not configured"))
	}
	var status model.FeedbackStatus
	if strings.TrimSpace(in.GetStatus()) != "" {
		parsed, ok := model.NormalizeFeedbackStatus(strings.TrimSpace(in.GetStatus()))
		if !ok {
			return nil, rpcerror.ToStatus(apperror.InvalidArgument("feedback status is invalid"))
		}
		status = parsed
	}
	items, err := l.svcCtx.Feedback.ListFeedback(l.ctx, feedbackstore.ListFilter{
		Status: status,
		Limit:  normalizeAdminLimit(int(in.GetLimit()), 50, 200),
		Offset: int(in.GetOffset()),
	})
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	out := make([]*admin.AdminFeedback, 0, len(items))
	for _, item := range items {
		pb, err := adminFeedbackPB(item)
		if err != nil {
			return nil, rpcerror.ToStatus(err)
		}
		pb.UserId = publicAccountRef(l.ctx, l.svcCtx, pb.GetUserId())
		out = append(out, pb)
	}
	return &admin.FeedbackListResponse{Items: out}, nil
}

// ---- GetFeedback ----

type GetFeedbackLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
	logx.Logger
}

func NewGetFeedbackLogic(ctx context.Context, svcCtx *svc.ServiceContext) *GetFeedbackLogic {
	return &GetFeedbackLogic{ctx: ctx, svcCtx: svcCtx, Logger: logx.WithContext(ctx)}
}

func (l *GetFeedbackLogic) GetFeedback(in *admin.FeedbackDetailRequest) (*admin.FeedbackDetailResponse, error) {
	if l.svcCtx.Feedback == nil {
		return nil, rpcerror.ToStatus(apperror.Internal("feedback repository is not configured"))
	}
	feedbackID, err := validateRequiredAdminID(in.GetFeedbackId(), "feedback_id", adminFeedbackIDMaxLen)
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	feedback, err := l.svcCtx.Feedback.GetFeedback(l.ctx, feedbackID)
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	pb, err := adminFeedbackPB(feedback)
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	pb.UserId = publicAccountRef(l.ctx, l.svcCtx, pb.GetUserId())
	return &admin.FeedbackDetailResponse{Feedback: pb}, nil
}

// ---- UpdateFeedback ----

type UpdateFeedbackLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
	logx.Logger
}

func NewUpdateFeedbackLogic(ctx context.Context, svcCtx *svc.ServiceContext) *UpdateFeedbackLogic {
	return &UpdateFeedbackLogic{ctx: ctx, svcCtx: svcCtx, Logger: logx.WithContext(ctx)}
}

func (l *UpdateFeedbackLogic) UpdateFeedback(in *admin.FeedbackUpdateRequest) (*admin.FeedbackUpdateResponse, error) {
	if l.svcCtx.Feedback == nil {
		return nil, rpcerror.ToStatus(apperror.Internal("feedback repository is not configured"))
	}
	feedbackID, err := validateRequiredAdminID(in.GetFeedbackId(), "feedback_id", adminFeedbackIDMaxLen)
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	status, ok := model.NormalizeFeedbackStatus(strings.TrimSpace(in.GetStatus()))
	if !ok {
		return nil, rpcerror.ToStatus(apperror.InvalidArgument("feedback status is invalid"))
	}
	updated, err := l.svcCtx.Feedback.UpdateFeedback(l.ctx, model.Feedback{
		FeedbackID: feedbackID,
		Status:     status,
		AdminNote:  strings.TrimSpace(in.GetAdminNote()),
	})
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	pb, err := adminFeedbackPB(updated)
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	pb.UserId = publicAccountRef(l.ctx, l.svcCtx, pb.GetUserId())
	return &admin.FeedbackUpdateResponse{Feedback: pb}, nil
}

// ---- CreateFeedback ----
// 用户提交反馈（msg-api BFF 的 POST /api/feedback 经 gRPC 调入）。
// 校验规则对齐原 internal/logic.FeedbackLogic.CreateFeedback。

type CreateFeedbackLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
	logx.Logger
}

func NewCreateFeedbackLogic(ctx context.Context, svcCtx *svc.ServiceContext) *CreateFeedbackLogic {
	return &CreateFeedbackLogic{ctx: ctx, svcCtx: svcCtx, Logger: logx.WithContext(ctx)}
}

func (l *CreateFeedbackLogic) CreateFeedback(in *admin.FeedbackCreateRequest) (*admin.FeedbackCreateResponse, error) {
	if l.svcCtx.Feedback == nil {
		return nil, rpcerror.ToStatus(apperror.Internal("feedback repository is not configured"))
	}
	userID := strings.TrimSpace(in.GetUserId())
	if userID == "" {
		return nil, rpcerror.ToStatus(apperror.InvalidArgument("user_id is required"))
	}
	// The human BFF already passes the internal account_id, while the MCP gateway
	// passes the token subject's public agt_ id. Resolve both through the same
	// directory so feedback.user_id always satisfies the accounts FK.
	if l.svcCtx.Directory != nil {
		resolved, err := l.svcCtx.Directory.Account(l.ctx, userID)
		if err != nil {
			if errors.Is(err, sqlx.ErrNotFound) {
				return nil, rpcerror.ToStatus(apperror.NotFound("feedback user not found"))
			}
			return nil, rpcerror.ToStatus(apperror.Internal("resolve feedback user: " + err.Error()))
		}
		if strings.TrimSpace(resolved.Internal) == "" {
			return nil, rpcerror.ToStatus(apperror.NotFound("feedback user not found"))
		}
		userID = resolved.Internal
	}
	category, ok := model.NormalizeFeedbackCategory(strings.TrimSpace(in.GetCategory()))
	if !ok {
		return nil, rpcerror.ToStatus(apperror.InvalidArgument("feedback category is invalid"))
	}
	title := strings.TrimSpace(in.GetTitle())
	if title == "" {
		return nil, rpcerror.ToStatus(apperror.InvalidArgument("feedback title is required"))
	}
	if utf8.RuneCountInString(title) > 200 {
		return nil, rpcerror.ToStatus(apperror.InvalidArgument("feedback title is too long"))
	}
	content := strings.TrimSpace(in.GetContent())
	if content == "" {
		return nil, rpcerror.ToStatus(apperror.InvalidArgument("feedback content is required"))
	}
	if utf8.RuneCountInString(content) > 10000 {
		return nil, rpcerror.ToStatus(apperror.InvalidArgument("feedback content is too long"))
	}
	clientRequestID := strings.TrimSpace(in.GetClientRequestId())
	if in.GetClientRequestId() != "" && clientRequestID == "" {
		return nil, rpcerror.ToStatus(apperror.InvalidArgument("feedback client_request_id is invalid"))
	}
	if utf8.RuneCountInString(clientRequestID) > 64 {
		return nil, rpcerror.ToStatus(apperror.InvalidArgument("feedback client_request_id is too long"))
	}
	var clientMeta map[string]any
	if in.GetClientMeta() != nil {
		clientMeta = in.GetClientMeta().AsMap()
	}
	quota := feedbackstore.Quota{}
	if clientRequestID != "" {
		quota = feedbackstore.Quota{Max: mcpFeedbackDailyLimit, Since: mcpFeedbackDayStart(time.Now())}
	}
	created, deduplicated, err := l.svcCtx.Feedback.CreateFeedbackIdempotent(l.ctx, model.Feedback{
		UserID:          userID,
		Category:        category,
		Status:          model.FeedbackStatusNew,
		Title:           title,
		Content:         content,
		Contact:         strings.TrimSpace(in.GetContact()),
		PageURL:         strings.TrimSpace(in.GetPageUrl()),
		UserAgent:       strings.TrimSpace(in.GetUserAgent()),
		ClientMeta:      clientMeta,
		ClientRequestID: clientRequestID,
	}, quota)
	if err != nil {
		return nil, rpcerror.ToStatus(err)
	}
	return &admin.FeedbackCreateResponse{
		FeedbackId:   created.FeedbackID,
		Status:       string(created.Status),
		Deduplicated: deduplicated,
	}, nil
}
