package logic

import (
	"context"
	"strings"
	"testing"

	"github.com/wujunhui99/agents_im/service/social/rpc/internal/friends/model"
	friends "github.com/wujunhui99/agents_im_protocol/friends/v1"
)

const (
	agtA = "agt_00000000000000000000AA"
	agtB = "agt_00000000000000000000BB"
	agtC = "agt_00000000000000000000CC"
)

func TestSameOwnerAgentsAreAutomaticFriendsAndCannotBeDeleted(t *testing.T) {
	ctx := context.Background()
	dir := newFakeDirectory()
	dir.addAccount("agentA", agtA)
	dir.addAccount("agentB", agtB)
	dir.addAccount("agentC", agtC)
	dir.setOwner("agentA", "owner1")
	dir.setOwner("agentB", "owner1")
	dir.setOwner("agentC", "owner2")
	modelRows := newFakeModel()
	svcCtx := newSvc(modelRows, dir)

	got, err := NewGetFriendshipLogic(ctx, svcCtx).GetFriendship(&friends.GetFriendshipRequest{UserId: agtA, FriendId: agtB})
	if err != nil {
		t.Fatalf("GetFriendship sibling: %v", err)
	}
	if got.GetFriendship().GetStatus() != "accepted" || !got.GetFriendship().GetIsFriend() {
		t.Fatalf("sibling friendship = %+v, want accepted", got.GetFriendship())
	}

	list, err := NewListFriendsLogic(ctx, svcCtx).ListFriends(&friends.ListFriendsRequest{UserId: agtA})
	if err != nil {
		t.Fatalf("ListFriends: %v", err)
	}
	if len(list.GetFriends()) != 1 || list.GetFriends()[0].GetPublicFriendId() != agtB {
		t.Fatalf("ListFriends sibling = %+v, want [%s]", list.GetFriends(), agtB)
	}

	added, err := NewAddFriendLogic(ctx, svcCtx).AddFriend(&friends.AddFriendRequest{UserId: agtA, FriendId: agtB})
	if err != nil {
		t.Fatalf("AddFriend sibling: %v", err)
	}
	if added.GetCreated() || added.GetFriendship().GetStatus() != "accepted" || !added.GetFriendship().GetIsFriend() {
		t.Fatalf("AddFriend sibling = %+v created=%v, want idempotent accepted", added.GetFriendship(), added.GetCreated())
	}
	if len(modelRows.rows) != 0 {
		t.Fatalf("AddFriend sibling wrote %d rows, want 0 (derived relation)", len(modelRows.rows))
	}

	// delete_friend must not remove the automatic relation.
	if _, err := NewDeleteFriendLogic(ctx, svcCtx).DeleteFriend(&friends.DeleteFriendRequest{UserId: agtA, FriendId: agtB}); err == nil {
		t.Fatal("DeleteFriend sibling succeeded, want explicit rejection")
	} else if !strings.Contains(err.Error(), "same-owner agent relationship") {
		t.Fatalf("DeleteFriend sibling error = %v", err)
	}
	after, err := NewGetFriendshipLogic(ctx, svcCtx).GetFriendship(&friends.GetFriendshipRequest{UserId: agtA, FriendId: agtB})
	if err != nil {
		t.Fatalf("GetFriendship after delete: %v", err)
	}
	if after.GetFriendship().GetStatus() != "accepted" || !after.GetFriendship().GetIsFriend() {
		t.Fatalf("sibling relation after delete = %+v", after.GetFriendship())
	}
	afterList, err := NewListFriendsLogic(ctx, svcCtx).ListFriends(&friends.ListFriendsRequest{UserId: agtA})
	if err != nil {
		t.Fatalf("ListFriends after delete: %v", err)
	}
	if len(afterList.GetFriends()) != 1 || afterList.GetFriends()[0].GetPublicFriendId() != agtB {
		t.Fatalf("ListFriends after delete = %+v", afterList.GetFriends())
	}

	// Cross-owner messaging stays gated by the normal friendship flow.
	cross, err := NewGetFriendshipLogic(ctx, svcCtx).GetFriendship(&friends.GetFriendshipRequest{UserId: agtA, FriendId: agtC})
	if err != nil {
		t.Fatalf("GetFriendship cross-owner: %v", err)
	}
	if cross.GetFriendship().GetStatus() != "none" || cross.GetFriendship().GetIsFriend() {
		t.Fatalf("cross-owner friendship = %+v, want none", cross.GetFriendship())
	}
	if _, err := NewAddFriendLogic(ctx, svcCtx).AddFriend(&friends.AddFriendRequest{UserId: agtA, FriendId: agtC}); err != nil {
		t.Fatalf("AddFriend cross-owner: %v", err)
	}
	crossPending, err := NewGetFriendshipLogic(ctx, svcCtx).GetFriendship(&friends.GetFriendshipRequest{UserId: agtA, FriendId: agtC})
	if err != nil {
		t.Fatalf("GetFriendship cross-owner pending: %v", err)
	}
	if crossPending.GetFriendship().GetStatus() != "pending" || crossPending.GetFriendship().GetIsFriend() {
		t.Fatalf("cross-owner pending = %+v", crossPending.GetFriendship())
	}
}

func TestDeleteFriendSiblingKeepsDeletedRowDerivedAccepted(t *testing.T) {
	ctx := context.Background()
	dir := newFakeDirectory()
	dir.addAccount("agentA", agtA)
	dir.addAccount("agentB", agtB)
	dir.setOwner("agentA", "owner1")
	dir.setOwner("agentB", "owner1")
	modelRows := newFakeModel()
	modelRows.rows[pairKey("agentA", "agentB")] = &model.Friendships{
		AccountId: "agentA", FriendAccountId: "agentB", Status: model.FriendshipStatusDeleted,
	}
	modelRows.rows[pairKey("agentB", "agentA")] = &model.Friendships{
		AccountId: "agentB", FriendAccountId: "agentA", Status: model.FriendshipStatusDeleted,
	}
	svcCtx := newSvc(modelRows, dir)
	got, err := NewGetFriendshipLogic(ctx, svcCtx).GetFriendship(&friends.GetFriendshipRequest{UserId: agtA, FriendId: agtB})
	if err != nil {
		t.Fatalf("GetFriendship: %v", err)
	}
	if got.GetFriendship().GetStatus() != "accepted" || !got.GetFriendship().GetIsFriend() {
		t.Fatalf("deleted-row sibling friendship = %+v, want accepted", got.GetFriendship())
	}
	list, err := NewListFriendsLogic(ctx, svcCtx).ListFriends(&friends.ListFriendsRequest{UserId: agtA})
	if err != nil {
		t.Fatalf("ListFriends: %v", err)
	}
	if len(list.GetFriends()) != 1 || list.GetFriends()[0].GetPublicFriendId() != agtB {
		t.Fatalf("ListFriends = %+v, want [%s]", list.GetFriends(), agtB)
	}
}
