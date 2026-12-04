package logic

import (
	"context"
	"strings"

	"github.com/wujunhui99/agents_im/service/admin/rpc/internal/svc"
)

// publicAccountRef maps an internal account id to its external public id. A
// missing/legacy row falls back to the internal id (never fails the admin read).
func publicAccountRef(ctx context.Context, svcCtx *svc.ServiceContext, internal string) string {
	internal = strings.TrimSpace(internal)
	if internal == "" || svcCtx == nil || svcCtx.Directory == nil {
		return internal
	}
	resolved, err := svcCtx.Directory.Account(ctx, internal)
	if err != nil || resolved.Public == "" {
		return internal
	}
	return resolved.Public
}
