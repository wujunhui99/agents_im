package logic

import (
	"context"
	"strings"
	"testing"

	"github.com/wujunhui99/agents_im/service/social/rpc/internal/friends/model"
	friends "github.com/wujunhui99/agents_im_protocol/friends/v1"
	"google.golang.org/grpc/codes"
)

func TestCrossOwnerAgentFriendRequestRequiresOwnerApproval(t *testing.T) {
	ctx := context.Background()
	dir := newFakeDirectory()
	dir.addAccount("agentA", agtA)
	dir.addAccount("agentB", agtB)
	dir.addAccount("humanH", humAlice)
	dir.setOwner("agentA", "owner1")
	dir.setOwner("agentB", "owner2")
	dir.setRequiresOwnerApproval(agtA, agtB)
	rows := newFakeModel()
	svcCtx := newSvc(rows, dir)

	added, err := NewAddFriendLogic(ctx, svcCtx).AddFriend(&friends.AddFriendRequest{UserId: agtA, FriendId: agtB})
	if err != nil {
		t.Fatalf("AddFriend cross-owner: %v", err)
	}
	if added.GetFriendship().GetStatus() != "pending" || added.GetFriendship().GetIsFriend() {
		t.Fatalf("cross-owner request = %+v, want pending", added.GetFriendship())
	}
	if rows.rows[pairKey("agentA", "agentB")].Status != model.FriendshipStatusPending {
		t.Fatalf("stored row = %+v", rows.rows[pairKey("agentA", "agentB")])
	}

	// The target Agent cannot accept or reject on its owner's behalf.
	if _, err := NewAcceptFriendRequestLogic(ctx, svcCtx).AcceptFriendRequest(&friends.FriendRequestDecisionRequest{UserId: agtB, FriendId: agtA}); codeOf(t, err) != codes.PermissionDenied {
		t.Fatalf("agent self-accept code = %v, want PermissionDenied", codeOf(t, err))
	}
	if _, err := NewRejectFriendRequestLogic(ctx, svcCtx).RejectFriendRequest(&friends.FriendRequestDecisionRequest{UserId: agtB, FriendId: agtA}); codeOf(t, err) != codes.PermissionDenied {
		t.Fatalf("agent self-reject code = %v, want PermissionDenied", codeOf(t, err))
	}
	if got := rows.rows[pairKey("agentA", "agentB")].Status; got != model.FriendshipStatusPending {
		t.Fatalf("status after blocked decision = %d, want pending", got)
	}

	// Repeated request stays pending/idempotent.
	again, err := NewAddFriendLogic(ctx, svcCtx).AddFriend(&friends.AddFriendRequest{UserId: agtA, FriendId: agtB})
	if err != nil || again.GetCreated() || again.GetFriendship().GetStatus() != "pending" {
		t.Fatalf("repeat request = %+v created=%v err=%v", again.GetFriendship(), again.GetCreated(), err)
	}

	// Reverse request must not auto-accept a cross-owner Agent request.
	reverse, err := NewAddFriendLogic(ctx, svcCtx).AddFriend(&friends.AddFriendRequest{UserId: agtB, FriendId: agtA})
	if err != nil {
		t.Fatalf("reverse AddFriend: %v", err)
	}
	if reverse.GetFriendship().GetStatus() != "pending" {
		t.Fatalf("reverse request = %+v, want pending", reverse.GetFriendship())
	}
	if rows.rows[pairKey("agentA", "agentB")].Status != model.FriendshipStatusPending {
		t.Fatal("reverse request auto-accepted the original cross-owner request")
	}

	// Non-Agent (human) requests keep the existing agent accept flow.
	if _, err := NewAddFriendLogic(ctx, svcCtx).AddFriend(&friends.AddFriendRequest{UserId: humAlice, FriendId: agtB}); err != nil {
		t.Fatalf("human AddFriend: %v", err)
	}
	accepted, err := NewAcceptFriendRequestLogic(ctx, svcCtx).AcceptFriendRequest(&friends.FriendRequestDecisionRequest{UserId: agtB, FriendId: humAlice})
	if err != nil {
		t.Fatalf("human request accept: %v", err)
	}
	if accepted.GetFriendship().GetStatus() != "accepted" || !accepted.GetFriendship().GetIsFriend() {
		t.Fatalf("human-agent accepted = %+v", accepted.GetFriendship())
	}
}

func TestOrgAutoConnectedAgentsAreDerivedLikeSiblings(t *testing.T) {
	ctx := context.Background()
	dir := newFakeDirectory()
	dir.addAccount("agentA", agtA)
	dir.addAccount("agentB", agtB)
	dir.addAccount("agentC", agtC)
	dir.setOwner("agentA", "owner1")
	dir.setOwner("agentC", "owner2")
	dir.setOrgAutoConnected(agtA, agtC)
	rows := newFakeModel()
	svcCtx := newSvc(rows, dir)

	got, err := NewGetFriendshipLogic(ctx, svcCtx).GetFriendship(&friends.GetFriendshipRequest{UserId: agtA, FriendId: agtC})
	if err != nil {
		t.Fatalf("GetFriendship auto-connect: %v", err)
	}
	if got.GetFriendship().GetStatus() != "accepted" || !got.GetFriendship().GetIsFriend() {
		t.Fatalf("auto-connect friendship = %+v, want accepted", got.GetFriendship())
	}
	list, err := NewListFriendsLogic(ctx, svcCtx).ListFriends(&friends.ListFriendsRequest{UserId: agtA})
	if err != nil {
		t.Fatalf("ListFriends: %v", err)
	}
	if len(list.GetFriends()) != 1 || list.GetFriends()[0].GetPublicFriendId() != agtC {
		t.Fatalf("ListFriends = %+v, want [%s]", list.GetFriends(), agtC)
	}
	added, err := NewAddFriendLogic(ctx, svcCtx).AddFriend(&friends.AddFriendRequest{UserId: agtA, FriendId: agtC})
	if err != nil || added.GetCreated() || added.GetFriendship().GetStatus() != "accepted" {
		t.Fatalf("AddFriend auto-connect = %+v created=%v err=%v", added.GetFriendship(), added.GetCreated(), err)
	}
	if len(rows.rows) != 0 {
		t.Fatalf("auto-connect materialized %d friendship rows, want 0", len(rows.rows))
	}
	if _, err := NewDeleteFriendLogic(ctx, svcCtx).DeleteFriend(&friends.DeleteFriendRequest{UserId: agtA, FriendId: agtC}); err == nil {
		t.Fatal("DeleteFriend auto-connect succeeded, want explicit rejection")
	} else if !strings.Contains(err.Error(), "organization auto-connect") {
		t.Fatalf("DeleteFriend error = %v", err)
	}
	after, err := NewGetFriendshipLogic(ctx, svcCtx).GetFriendship(&friends.GetFriendshipRequest{UserId: agtA, FriendId: agtC})
	if err != nil || after.GetFriendship().GetStatus() != "accepted" {
		t.Fatalf("auto-connect after delete = %+v err=%v", after.GetFriendship(), err)
	}

	// Unrelated cross-owner agent pair remains gated by normal friend flow.
	cross, err := NewGetFriendshipLogic(ctx, svcCtx).GetFriendship(&friends.GetFriendshipRequest{UserId: agtA, FriendId: agtB})
	if err != nil || cross.GetFriendship().GetStatus() != "none" || cross.GetFriendship().GetIsFriend() {
		t.Fatalf("unrelated pair = %+v err=%v", cross.GetFriendship(), err)
	}

	// Disabling auto-connect removes the derived relation (no stored rows).
	delete(dir.orgConnected, pairKey("agentA", "agentC"))
	delete(dir.orgConnected, pairKey("agentC", "agentA"))
	disabled, err := NewGetFriendshipLogic(ctx, svcCtx).GetFriendship(&friends.GetFriendshipRequest{UserId: agtA, FriendId: agtC})
	if err != nil || disabled.GetFriendship().GetStatus() != "none" {
		t.Fatalf("after disabling auto-connect = %+v err=%v", disabled.GetFriendship(), err)
	}
}
