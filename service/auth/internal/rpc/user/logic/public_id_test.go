package logic

import (
	"context"
	"strings"
	"testing"

	"github.com/wujunhui99/agents_im/pkg/publicid"
	userpb "github.com/wujunhui99/agents_im_protocol/user/v1"
)

// CreateUser mints the external hum_ id next to the internal snowflake id, and
// the read path accepts either representation (issue #704's 180-day window).
func TestCreateUserMintsPublicIDAndReadsByEitherID(t *testing.T) {
	ctx := context.Background()
	store := newFakeStore()
	svcCtx := newTestSvc(store, &fakeAvatarValidator{})

	created, err := NewCreateUserLogic(ctx, svcCtx).CreateUser(&userpb.CreateUserRequest{
		Email:       "public-id@example.test",
		DisplayName: "Public ID",
	})
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	user := created.GetUser()
	internalID := user.GetUserId()
	publicID := user.GetPublicUserId()
	if internalID == "" {
		t.Fatal("internal user_id is empty")
	}
	if publicID == "" || !strings.HasPrefix(publicID, "hum_") {
		t.Fatalf("public_user_id = %q, want hum_...", publicID)
	}
	if !publicid.IsPublicID(publicID) {
		t.Fatalf("public_user_id = %q is not a valid public id", publicID)
	}
	if internalID == publicID {
		t.Fatal("public id must not equal the internal account id")
	}

	byInternal, err := NewGetUserByIDLogic(ctx, svcCtx).GetUserByID(&userpb.GetUserByIDRequest{UserId: internalID})
	if err != nil {
		t.Fatalf("GetUserByID(internal): %v", err)
	}
	if byInternal.GetUser().GetPublicUserId() != publicID {
		t.Fatalf("GetUserByID(internal) public = %q, want %q", byInternal.GetUser().GetPublicUserId(), publicID)
	}
	byPublic, err := NewGetUserByIDLogic(ctx, svcCtx).GetUserByID(&userpb.GetUserByIDRequest{UserId: publicID})
	if err != nil {
		t.Fatalf("GetUserByID(public): %v", err)
	}
	if byPublic.GetUser().GetUserId() != internalID {
		t.Fatalf("GetUserByID(public) internal = %q, want %q", byPublic.GetUser().GetUserId(), internalID)
	}

	batch, err := NewGetUsersByIDsLogic(ctx, svcCtx).GetUsersByIDs(&userpb.GetUsersByIDsRequest{
		UserIds: []string{internalID, publicID},
	})
	if err != nil {
		t.Fatalf("GetUsersByIDs: %v", err)
	}
	if len(batch.GetUsers()) != 1 {
		t.Fatalf("mixed internal/public refs resolved %d users, want 1", len(batch.GetUsers()))
	}
}
