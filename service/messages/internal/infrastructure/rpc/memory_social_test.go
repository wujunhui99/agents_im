package rpc

import (
	"context"
	"errors"
	"testing"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	domainerrors "github.com/wujunhui99/agents_im/service/messages/internal/domain/errors"
	domainmodel "github.com/wujunhui99/agents_im/service/messages/internal/domain/model"
	"github.com/wujunhui99/agents_im/service/messages/internal/groupsrpc"
	"github.com/wujunhui99/agents_im/service/messages/internal/memoryseed"
)

func testSocial() *MemorySocial {
	return NewMemorySocial(&memoryseed.Seed{
		Friendships: [][]string{{"1001", "1002"}},
		GroupMembers: map[string][]string{
			"5001": {"1001", "1002", "1003"},
		},
	})
}

func TestMemorySocialFriendship(t *testing.T) {
	social := testSocial()
	ctx := context.Background()

	for _, pair := range [][2]string{{"1001", "1002"}, {"1002", "1001"}} {
		friends, err := social.AreFriends(ctx, pair[0], pair[1])
		if err != nil || !friends {
			t.Fatalf("AreFriends(%s,%s) = %v, %v; want true", pair[0], pair[1], friends, err)
		}
	}
	for _, pair := range [][2]string{{"1001", "1003"}, {"1001", "1001"}, {"", "1002"}} {
		friends, err := social.AreFriends(ctx, pair[0], pair[1])
		if err != nil || friends {
			t.Fatalf("AreFriends(%q,%q) = %v, %v; want false", pair[0], pair[1], friends, err)
		}
	}
}

func TestMemorySocialListMembers(t *testing.T) {
	social := testSocial()
	ctx := context.Background()

	resp, err := social.ListMembers(ctx, groupsrpc.ListMembersRequest{GroupID: "5001", RequesterUserID: "1002"})
	if err != nil {
		t.Fatalf("ListMembers(member): %v", err)
	}
	if len(resp.Members) != 3 || resp.Members[0].UserID != "1001" || resp.Members[2].UserID != "1003" {
		t.Fatalf("members = %+v", resp.Members)
	}

	if _, err := social.ListMembers(ctx, groupsrpc.ListMembersRequest{GroupID: "5001", RequesterUserID: "9999"}); appErrorCode(err) != apperror.CodeForbidden {
		t.Fatalf("non-member err = %v, want forbidden", err)
	}
	if _, err := social.ListMembers(ctx, groupsrpc.ListMembersRequest{GroupID: "5001"}); appErrorCode(err) != apperror.CodeForbidden {
		t.Fatalf("missing requester err = %v, want forbidden", err)
	}
	if _, err := social.ListMembers(ctx, groupsrpc.ListMembersRequest{GroupID: "missing", RequesterUserID: "1001"}); appErrorCode(err) != apperror.CodeNotFound {
		t.Fatalf("unknown group err = %v, want not found", err)
	}
}

func TestMemoryAccessCheckerSingleChat(t *testing.T) {
	access := NewAccess(testSocial())
	ctx := context.Background()
	conversation, err := domainmodel.ParseConversationID("single:1001:1002")
	if err != nil {
		t.Fatalf("conversation: %v", err)
	}
	if err := access.EnsureReadable(ctx, "1001", conversation); err != nil {
		t.Fatalf("participant must be allowed: %v", err)
	}
	if err := access.EnsureReadable(ctx, "1003", conversation); domainerrors.CodeOf(err) != domainerrors.CodeForbidden {
		t.Fatalf("non-participant err = %v, want forbidden", err)
	}
}

func TestMemoryAccessCheckerGroupChat(t *testing.T) {
	access := NewAccess(testSocial())
	ctx := context.Background()
	conversation, err := domainmodel.ParseConversationID("group:5001")
	if err != nil {
		t.Fatalf("conversation: %v", err)
	}
	if err := access.EnsureReadable(ctx, "1001", conversation); err != nil {
		t.Fatalf("group member must be allowed: %v", err)
	}
	if err := access.EnsureReadable(ctx, "9999", conversation); domainerrors.CodeOf(err) != domainerrors.CodeForbidden {
		t.Fatalf("non-member err = %v, want forbidden", err)
	}
	if err := access.EnsureReadable(ctx, "1001", mustParseConversation(t, "group:missing")); domainerrors.CodeOf(err) != domainerrors.CodeNotFound {
		t.Fatalf("unknown group err = %v, want not found", err)
	}
}

func TestMemorySocialEmptySeedDenies(t *testing.T) {
	social := NewMemorySocial(nil)
	ctx := context.Background()
	friends, err := social.AreFriends(ctx, "1001", "1002")
	if err != nil || friends {
		t.Fatalf("empty seed friendship = %v, %v; want false", friends, err)
	}
	if _, err := social.ListMembers(ctx, groupsrpc.ListMembersRequest{GroupID: "5001", RequesterUserID: "1001"}); appErrorCode(err) != apperror.CodeNotFound {
		t.Fatalf("empty seed group err = %v, want not found", err)
	}
}

func mustParseConversation(t *testing.T, raw string) domainmodel.ConversationID {
	t.Helper()
	id, err := domainmodel.ParseConversationID(raw)
	if err != nil {
		t.Fatalf("ParseConversationID(%q): %v", raw, err)
	}
	return id
}

func appErrorCode(err error) apperror.Code {
	var appErr *apperror.Error
	if errors.As(err, &appErr) {
		return appErr.Code
	}
	return ""
}
