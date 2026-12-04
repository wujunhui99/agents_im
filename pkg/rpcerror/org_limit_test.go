package rpcerror

import (
	"strings"
	"testing"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestOrgMemberLimitMapsToFailedPreconditionWithPrefix(t *testing.T) {
	out := ToStatus(apperror.OrgMemberLimitReached("organization member limit reached (5)"))
	st, _ := status.FromError(out)
	if st.Code() != codes.FailedPrecondition {
		t.Fatalf("code = %v, want FailedPrecondition", st.Code())
	}
	if !strings.HasPrefix(st.Message(), "ORG_MEMBER_LIMIT_REACHED: ") {
		t.Fatalf("message = %q, want ORG_MEMBER_LIMIT_REACHED prefix", st.Message())
	}
}
