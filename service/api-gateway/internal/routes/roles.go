package routes

import (
	"context"
	"fmt"

	"google.golang.org/grpc"

	adminpb "github.com/wujunhui99/agents_im_protocol/admin/v1"

	"github.com/wujunhui99/agents_im/pkg/rpcerror"
)

// AdminRoleResolver answers role checks through admin.v1.Admin/GetUserDetail:
// the account type is the role (e.g. "admin", "test", "user"). Using admin-rpc
// keeps the gateway a pure edge process with no database access.
type AdminRoleResolver struct {
	conn grpc.ClientConnInterface
}

// NewAdminRoleResolver wires the resolver to the admin upstream connection.
func NewAdminRoleResolver(conn grpc.ClientConnInterface) *AdminRoleResolver {
	return &AdminRoleResolver{conn: conn}
}

// HasRole reports whether userID's account type equals role.
func (r *AdminRoleResolver) HasRole(ctx context.Context, userID, role string) (bool, error) {
	if r == nil || r.conn == nil {
		return false, fmt.Errorf("admin role resolver has no upstream connection")
	}
	request := &adminpb.UserDetailRequest{AccountId: userID}
	reply := &adminpb.UserDetailResponse{}
	if err := r.conn.Invoke(ctx, "/admin.v1.Admin/GetUserDetail", request, reply); err != nil {
		return false, rpcerror.FromStatus(err)
	}
	return reply.GetUser().GetAccountType() == role, nil
}
