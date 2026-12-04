package organizations

import (
	"errors"
	"testing"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	orgpb "github.com/wujunhui99/agents_im_protocol/org/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestAPIErrorReconstructsOrgMemberLimit(t *testing.T) {
	err := apiError(status.Error(codes.FailedPrecondition, "ORG_MEMBER_LIMIT_REACHED: organization member limit reached (5)"))
	var appErr *apperror.Error
	if !errors.As(err, &appErr) {
		t.Fatalf("error = %T %v, want apperror", err, err)
	}
	if appErr.Code != apperror.CodeOrgMemberLimitReached {
		t.Fatalf("code = %q, want %q", appErr.Code, apperror.CodeOrgMemberLimitReached)
	}
	if appErr.Message != "organization member limit reached (5)" {
		t.Fatalf("message = %q", appErr.Message)
	}
}

func TestToOrganizationPrefersPublicID(t *testing.T) {
	got := toOrganization(&orgpb.Organization{
		OrgId:       "123456789",
		PublicOrgId: "org_0000000000000000000001",
		Name:        "Team",
		MaxMembers:  200,
		MemberCount: 2,
		Status:      "active",
	})
	if got.OrgID != "org_0000000000000000000001" {
		t.Fatalf("org_id = %q, want public id", got.OrgID)
	}
	if got.MemberCount != 2 || got.MaxMembers != 200 {
		t.Fatalf("counts = %d/%d", got.MemberCount, got.MaxMembers)
	}
}
