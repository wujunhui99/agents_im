package logic

import (
	"context"
	"strings"

	"errors"
	"github.com/wujunhui99/agents_im/pkg/apperror"

	"github.com/wujunhui99/agents_im/pkg/publicid"
	"github.com/wujunhui99/agents_im/pkg/publicid/pg"
	domainmodel "github.com/wujunhui99/agents_im/service/messages/internal/domain/model"
	"github.com/wujunhui99/agents_im/service/messages/internal/svc"
)

// resolveAccountRef normalises an inbound account reference: a hum_... public id
// is resolved to the internal account id, a legacy numeric id passes through.
// This is the 180-day inbound compatibility window of issue #704.
func resolveAccountRef(ctx context.Context, svcCtx *svc.ServiceContext, ref, field string) (string, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" || !publicid.IsPublicID(ref) {
		return ref, nil
	}
	if svcCtx == nil || svcCtx.Directory == nil {
		return "", apperror.Internal("public id directory is not configured")
	}
	resolved, err := svcCtx.Directory.Account(ctx, ref)
	if err != nil {
		if errors.Is(err, publicidpg.ErrNotFound) {
			return "", apperror.NotFound(field + " not found")
		}
		return "", apperror.Internal("resolve " + field)
	}
	return resolved.Internal, nil
}

// resolveGroupRef resolves a grp_... reference to the internal group id; a
// legacy numeric id passes through.
func resolveGroupRef(ctx context.Context, svcCtx *svc.ServiceContext, ref, field string) (string, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" || !publicid.IsPublicID(ref) {
		return ref, nil
	}
	if svcCtx == nil || svcCtx.Directory == nil {
		return "", apperror.Internal("public id directory is not configured")
	}
	resolved, err := svcCtx.Directory.Group(ctx, ref)
	if err != nil {
		if errors.Is(err, publicidpg.ErrNotFound) {
			return "", apperror.NotFound(field + " not found")
		}
		return "", apperror.Internal("resolve " + field)
	}
	return resolved.Internal, nil
}

// resolveMessageRef resolves a msg_... server_msg_id to the internal message id;
// a legacy numeric id passes through.
func resolveMessageRef(ctx context.Context, svcCtx *svc.ServiceContext, ref string) (string, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" || !publicid.IsPublicID(ref) {
		return ref, nil
	}
	if svcCtx == nil || svcCtx.Directory == nil {
		return "", apperror.Internal("public id directory is not configured")
	}
	resolved, err := svcCtx.Directory.Message(ctx, ref)
	if err != nil {
		if errors.Is(err, publicidpg.ErrNotFound) {
			return "", apperror.NotFound("message not found")
		}
		return "", apperror.Internal("resolve message")
	}
	return resolved.Internal, nil
}

// normalizeConversationRef keeps the Phase-1 conversation_id format
// (group:<id> / single:<a>:<b>) but lets its components be public ids. The
// frontend builds `group:${groupId}` from the public group_id it received, so
// the gateway must translate that back to the internal component before the
// message/state queries see it. Legacy numeric components pass through.
func normalizeConversationRef(ctx context.Context, svcCtx *svc.ServiceContext, raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	switch {
	case strings.HasPrefix(raw, "group:"):
		groupRef := strings.TrimPrefix(raw, "group:")
		groupID, err := resolveGroupRef(ctx, svcCtx, groupRef, "group_id")
		if err != nil {
			return "", err
		}
		return "group:" + groupID, nil
	case strings.HasPrefix(raw, "single:"):
		parts := strings.Split(raw, ":")
		if len(parts) != 3 {
			return raw, nil
		}
		// The wire argument is conversation_id: report that entity, not the
		// internal user_id component (MCP e2e N2).
		left, err := resolveAccountRef(ctx, svcCtx, parts[1], "conversation_id")
		if err != nil {
			return "", err
		}
		right, err := resolveAccountRef(ctx, svcCtx, parts[2], "conversation_id")
		if err != nil {
			return "", err
		}
		conversationID, err := domainmodel.NewSingleConversationID(left, right)
		if err != nil {
			return "", apperror.InvalidArgument("conversation_id is invalid")
		}
		return conversationID.String(), nil
	default:
		return raw, nil
	}
}
