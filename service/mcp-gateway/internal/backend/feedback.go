package backend

import (
	"context"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/rpcerror"
	"github.com/wujunhui99/agents_im/service/admin/rpc/adminclient"
	adminv1 "github.com/wujunhui99/agents_im_protocol/admin/v1"
	"google.golang.org/protobuf/types/known/structpb"
)

// CreateFeedbackInput is the MCP submit_feedback payload. UserID is always the
// authenticated Agent account; ClientMeta is server-generated only.
type CreateFeedbackInput struct {
	UserID          string
	Category        string
	Title           string
	Content         string
	ClientRequestID string
	ClientMeta      map[string]any
}

// CreateFeedbackResult is the existing feedback id plus idempotency state.
type CreateFeedbackResult struct {
	FeedbackID   string
	Status       string
	Deduplicated bool
}

// FeedbackBackend is the narrow port the submit_feedback tool depends on.
type FeedbackBackend interface {
	CreateFeedback(ctx context.Context, in CreateFeedbackInput) (CreateFeedbackResult, error)
}

// FeedbackRPCBackend talks to admin-rpc, the feedback data owner.
type FeedbackRPCBackend struct {
	admin adminclient.Admin
}

var _ FeedbackBackend = (*FeedbackRPCBackend)(nil)

func NewFeedbackRPCBackend(admin adminclient.Admin) *FeedbackRPCBackend {
	return &FeedbackRPCBackend{admin: admin}
}

func (b *FeedbackRPCBackend) CreateFeedback(ctx context.Context, in CreateFeedbackInput) (CreateFeedbackResult, error) {
	var meta *structpb.Struct
	if len(in.ClientMeta) > 0 {
		var err error
		meta, err = structpb.NewStruct(in.ClientMeta)
		if err != nil {
			return CreateFeedbackResult{}, apperror.Internal("feedback metadata is invalid")
		}
	}
	resp, err := b.admin.CreateFeedback(ctx, &adminv1.FeedbackCreateRequest{
		UserId:          in.UserID,
		Category:        in.Category,
		Title:           in.Title,
		Content:         in.Content,
		ClientMeta:      meta,
		ClientRequestId: in.ClientRequestID,
	})
	if err != nil {
		return CreateFeedbackResult{}, rpcerror.FromStatus(err)
	}
	return CreateFeedbackResult{
		FeedbackID:   resp.GetFeedbackId(),
		Status:       resp.GetStatus(),
		Deduplicated: resp.GetDeduplicated(),
	}, nil
}
