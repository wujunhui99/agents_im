package service

import (
	"context"
	"strings"
	"testing"
)

var (
	testOrgA = "org_" + strings.Repeat("a", 22)
	testOrgB = "org_" + strings.Repeat("b", 22)
)

func TestAssignRemoveMailboxOrganizationOwnerOnly(t *testing.T) {
	store := newFakeStore(testNow)
	svc := newTestService(store)
	ctx := context.Background()

	primary := store.seedMailbox(testAgentA, "clink-one")
	other := store.seedMailbox(testAgentB, "clink-two")

	assigned, err := svc.AssignMailboxOrganization(ctx, testAgentA, primary.ID.String(), testOrgA)
	if err != nil {
		t.Fatalf("AssignMailboxOrganization: %v", err)
	}
	if assigned.OrgID != testOrgA || assigned.Status != MailboxStatusActive || assigned.ID != primary.ID {
		t.Fatalf("assigned mailbox = %#v", assigned)
	}
	// Assigning the same org again is idempotent.
	again, err := svc.AssignMailboxOrganization(ctx, testAgentA, primary.ID.String(), testOrgA)
	if err != nil || again.OrgID != testOrgA {
		t.Fatalf("idempotent assign = %#v, %v", again, err)
	}
	// Re-assigning moves the single owning organization.
	moved, err := svc.AssignMailboxOrganization(ctx, testAgentA, primary.ID.String(), testOrgB)
	if err != nil || moved.OrgID != testOrgB {
		t.Fatalf("re-assign = %#v, %v", moved, err)
	}
	if _, err := svc.AssignMailboxOrganization(ctx, testAgentA, primary.ID.String(), testOrgA); err != nil {
		t.Fatalf("move back: %v", err)
	}

	// Another Agent cannot assign or remove this mailbox.
	_, err = svc.AssignMailboxOrganization(ctx, testAgentB, primary.ID.String(), testOrgB)
	requireServiceError(t, err, CodeNotFound, "")
	_, err = svc.RemoveMailboxOrganization(ctx, testAgentB, primary.ID.String())
	requireServiceError(t, err, CodeNotFound, "")

	// The other Agent owns its own mailbox and may assign it.
	otherAssigned, err := svc.AssignMailboxOrganization(ctx, testAgentB, other.ID.String(), testOrgA)
	if err != nil || otherAssigned.OrgID != testOrgA {
		t.Fatalf("other agent assign = %#v, %v", otherAssigned, err)
	}

	listed, err := svc.ListOrganizationMailboxes(ctx, testOrgA)
	if err != nil {
		t.Fatalf("ListOrganizationMailboxes: %v", err)
	}
	if len(listed) != 2 {
		t.Fatalf("org A mailboxes = %#v, want 2", listed)
	}
	for _, mailbox := range listed {
		if mailbox.OrgID != testOrgA || mailbox.Status == "" {
			t.Fatalf("listed mailbox = %#v", mailbox)
		}
	}
	seen := map[string]bool{}
	for _, mailbox := range listed {
		seen[mailbox.ID.String()] = true
	}
	if !seen[primary.ID.String()] || !seen[other.ID.String()] {
		t.Fatalf("org mailboxes = %#v, want %s and %s", listed, primary.ID, other.ID)
	}

	removed, err := svc.RemoveMailboxOrganization(ctx, testAgentA, primary.ID.String())
	if err != nil || removed.OrgID != "" || removed.Status != MailboxStatusActive {
		t.Fatalf("RemoveMailboxOrganization = %#v, %v", removed, err)
	}
	// Removing again is idempotent.
	if again, err := svc.RemoveMailboxOrganization(ctx, testAgentA, primary.ID.String()); err != nil || again.OrgID != "" {
		t.Fatalf("idempotent remove = %#v, %v", again, err)
	}
	listed, err = svc.ListOrganizationMailboxes(ctx, testOrgA)
	if err != nil || len(listed) != 1 || listed[0].ID != other.ID {
		t.Fatalf("org A after remove = %#v, %v", listed, err)
	}
	empty, err := svc.ListOrganizationMailboxes(ctx, testOrgB)
	if err != nil || empty == nil || len(empty) != 0 {
		t.Fatalf("empty org list = %#v, %v", empty, err)
	}
}

func TestOrganizationSharingValidation(t *testing.T) {
	store := newFakeStore(testNow)
	svc := newTestService(store)
	ctx := context.Background()
	mailbox := store.seedMailbox(testAgentA, "clink-one")

	_, err := svc.AssignMailboxOrganization(ctx, testAgentA, mailbox.ID.String(), "not-an-org")
	requireServiceError(t, err, CodeInvalidArgument, "org_id")
	_, err = svc.AssignMailboxOrganization(ctx, testAgentA, "", testOrgA)
	requireServiceError(t, err, CodeInvalidArgument, "mailbox_id")
	_, err = svc.AssignMailboxOrganization(ctx, testAgentA, "not-a-uuid", testOrgA)
	requireServiceError(t, err, CodeInvalidArgument, "mailbox_id")
	_, err = svc.ListOrganizationMailboxes(ctx, "org_short")
	requireServiceError(t, err, CodeInvalidArgument, "org_id")
	_, err = svc.RemoveMailboxOrganization(ctx, "bad-agent", mailbox.ID.String())
	requireServiceError(t, err, CodeInvalidArgument, "owner_account_id")
}

func TestOrganizationMailboxesDeriveStatusPerOwnerAndMessageReadIsReadOnly(t *testing.T) {
	store := newFakeStore(testNow)
	svc := newTestService(store)
	ctx := context.Background()

	// Agent A has 4 mailboxes with the default free quota of 3, so the fourth
	// is read_only; sharing preserves that derived status.
	first := store.seedMailbox(testAgentA, "clink-one")
	second := store.addMailbox(testAgentA, "clink-two", "agtim.xyz", false, testNow.Add(1))
	third := store.addMailbox(testAgentA, "clink-three", "agtim.xyz", false, testNow.Add(2))
	fourth := store.addMailbox(testAgentA, "clink-four", "agtim.xyz", false, testNow.Add(3))
	for _, mailbox := range []Mailbox{first, second, third, fourth} {
		if _, err := svc.AssignMailboxOrganization(ctx, testAgentA, mailbox.ID.String(), testOrgA); err != nil {
			t.Fatalf("assign %s: %v", mailbox.Address, err)
		}
	}
	listed, err := svc.ListOrganizationMailboxes(ctx, testOrgA)
	if err != nil {
		t.Fatalf("ListOrganizationMailboxes: %v", err)
	}
	if len(listed) != 4 || listed[0].Status != MailboxStatusActive || listed[1].Status != MailboxStatusActive ||
		listed[2].Status != MailboxStatusActive || listed[3].Status != MailboxStatusReadOnly {
		t.Fatalf("derived statuses = %#v", listed)
	}

	// Seed a message in third and in an unshared mailbox of another Agent.
	message := store.seedMessage(third.ID, Message{
		FromAddress: "sender@example.com", To: []string{third.Address}, Subject: "shared subject",
		TextBody: "shared body", Cc: []string{"cc@example.com"},
	})
	unshared := store.seedMailbox(testAgentB, "clink-unshared")
	store.seedMessage(unshared.ID, Message{FromAddress: "x@example.com", To: []string{unshared.Address}, Subject: "private"})

	page, err := svc.ListOrganizationInbox(ctx, testOrgA, third.ID.String(), InboxQuery{})
	if err != nil {
		t.Fatalf("ListOrganizationInbox: %v", err)
	}
	if len(page.Messages) != 1 || page.Messages[0].ID != message.ID || page.Messages[0].Subject != "shared subject" {
		t.Fatalf("org inbox = %#v", page)
	}

	read, err := svc.GetOrganizationMessage(ctx, testOrgA, third.ID.String(), ExternalMessageID(message.ID))
	if err != nil {
		t.Fatalf("GetOrganizationMessage: %v", err)
	}
	if read.Subject != "shared subject" || read.ReadAt != nil || len(store.markReadCalls) != 0 {
		t.Fatalf("shared read mutated state: message=%#v markReadCalls=%v", read, store.markReadCalls)
	}
	if len(store.getMessageCalls) != 1 {
		t.Fatalf("non-mutating GetMessage calls = %v", store.getMessageCalls)
	}
	// The shared read must not mark the owner's message read either.
	stored := store.messages[third.ID][0].message
	if stored.ReadAt != nil {
		t.Fatalf("stored read_at = %v, shared read must not mark it", stored.ReadAt)
	}
	ownerRead, err := svc.GetMessage(ctx, testAgentA, ExternalMessageID(message.ID), third.ID.String())
	if err != nil {
		t.Fatalf("owner GetMessage: %v", err)
	}
	if ownerRead.ReadAt == nil {
		t.Fatal("owner GetMessage must still mark the message read")
	}

	// Other organization cannot see the mailbox, its inbox or its message.
	if list, err := svc.ListOrganizationMailboxes(ctx, testOrgB); err != nil || len(list) != 0 {
		t.Fatalf("other org mailboxes = %#v, %v", list, err)
	}
	_, err = svc.ListOrganizationInbox(ctx, testOrgB, third.ID.String(), InboxQuery{})
	requireServiceError(t, err, CodeNotFound, "")
	_, err = svc.GetOrganizationMessage(ctx, testOrgB, third.ID.String(), ExternalMessageID(message.ID))
	requireServiceError(t, err, CodeNotFound, "")
	_, err = svc.GetOrganizationMessage(ctx, testOrgA, third.ID.String(), "msg_missing")
	requireServiceError(t, err, CodeNotFound, "")
	_, err = svc.ListOrganizationInbox(ctx, testOrgA, "not-a-uuid", InboxQuery{})
	requireServiceError(t, err, CodeNotFound, "")
	_, err = svc.ListOrganizationInbox(ctx, testOrgA, "", InboxQuery{})
	requireServiceError(t, err, CodeInvalidArgument, "mailbox_id")

	// Paging validation and cursor binding behave like owner inbox reads.
	_, err = svc.ListOrganizationInbox(ctx, testOrgA, third.ID.String(), InboxQuery{Limit: "0"})
	requireServiceError(t, err, CodeInvalidArgument, "limit")
	_, err = svc.ListOrganizationInbox(ctx, testOrgA, third.ID.String(), InboxQuery{UnreadOnly: "maybe"})
	requireServiceError(t, err, CodeInvalidArgument, "unread_only")
	_, err = svc.ListOrganizationInbox(ctx, testOrgA, third.ID.String(), InboxQuery{Cursor: "bad"})
	requireServiceError(t, err, CodeInvalidArgument, "cursor")
}
