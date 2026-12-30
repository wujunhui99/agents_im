package backend

import (
	"context"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/rpcerror"
	"github.com/wujunhui99/agents_im/service/social/rpc/groupsclient"
)

// UpdateGroupInput is the normalized group metadata update request.
type UpdateGroupInput struct {
	GroupID        string
	OperatorUserID string
	Name           string
	Description    string
	Announcement   string
}

// GroupManageBackend exposes group metadata and membership management that the
// web groups API already supports.
type GroupManageBackend interface {
	GetGroup(ctx context.Context, userID, groupID string) (*Group, error)
	UpdateGroup(ctx context.Context, in UpdateGroupInput) (*Group, error)
	AddGroupMember(ctx context.Context, operatorUserID, groupID, userID string) (*GroupMember, bool, error)
	LeaveGroup(ctx context.Context, userID, groupID string) (*GroupMember, error)
	KickGroupMember(ctx context.Context, operatorUserID, groupID, userID string) (*GroupMember, error)
}

func (b *RPCBackend) GetGroup(ctx context.Context, userID, groupID string) (*Group, error) {
	if b.groups == nil {
		return nil, apperror.Internal("group backend is not configured")
	}
	resp, err := b.groups.GetGroup(ctx, &groupsclient.GetGroupRequest{GroupId: groupID, RequesterUserId: userID})
	if err != nil {
		return nil, rpcerror.FromStatus(err)
	}
	group, ok := groupFromPBWithOK(resp.GetGroup())
	if !ok {
		return nil, apperror.Internal("group public projection is unavailable")
	}
	return group, nil
}

func (b *RPCBackend) UpdateGroup(ctx context.Context, in UpdateGroupInput) (*Group, error) {
	if b.groups == nil {
		return nil, apperror.Internal("group backend is not configured")
	}
	resp, err := b.groups.UpdateGroup(ctx, &groupsclient.UpdateGroupRequest{
		GroupId:        in.GroupID,
		OperatorUserId: in.OperatorUserID,
		Name:           in.Name,
		Description:    in.Description,
		Announcement:   in.Announcement,
	})
	if err != nil {
		return nil, rpcerror.FromStatus(err)
	}
	group, ok := groupFromPBWithOK(resp.GetGroup())
	if !ok {
		return nil, apperror.Internal("group public projection is unavailable")
	}
	return group, nil
}

func (b *RPCBackend) AddGroupMember(ctx context.Context, operatorUserID, groupID, userID string) (*GroupMember, bool, error) {
	if b.groups == nil {
		return nil, false, apperror.Internal("group backend is not configured")
	}
	resp, err := b.groups.AddMember(ctx, &groupsclient.AddMemberRequest{
		GroupId:        groupID,
		OperatorUserId: operatorUserID,
		UserId:         userID,
	})
	if err != nil {
		return nil, false, rpcerror.FromStatus(err)
	}
	member := groupMemberFromPB(resp.GetMember())
	if member == nil {
		return nil, false, apperror.Internal("group member public projection is unavailable")
	}
	return member, resp.GetAlreadyMember(), nil
}

func (b *RPCBackend) LeaveGroup(ctx context.Context, userID, groupID string) (*GroupMember, error) {
	if b.groups == nil {
		return nil, apperror.Internal("group backend is not configured")
	}
	resp, err := b.groups.LeaveGroup(ctx, &groupsclient.LeaveGroupRequest{GroupId: groupID, UserId: userID})
	if err != nil {
		return nil, rpcerror.FromStatus(err)
	}
	member := groupMemberFromPB(resp.GetMember())
	if member == nil {
		return nil, apperror.Internal("group member public projection is unavailable")
	}
	return member, nil
}

func (b *RPCBackend) KickGroupMember(ctx context.Context, operatorUserID, groupID, userID string) (*GroupMember, error) {
	if b.groups == nil {
		return nil, apperror.Internal("group backend is not configured")
	}
	resp, err := b.groups.KickMember(ctx, &groupsclient.KickMemberRequest{
		GroupId:        groupID,
		OperatorUserId: operatorUserID,
		UserId:         userID,
	})
	if err != nil {
		return nil, rpcerror.FromStatus(err)
	}
	member := groupMemberFromPB(resp.GetMember())
	if member == nil {
		return nil, apperror.Internal("group member public projection is unavailable")
	}
	return member, nil
}

// groupFromPBWithOK reuses groupFromPB but distinguishes a nil/invalid
// projection from a valid group so a broken response fails loudly.
func groupFromPBWithOK(item *groupsclient.Group) (*Group, bool) {
	group := groupFromPB(item)
	if group == nil {
		return nil, false
	}
	return group, true
}
