package service

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

const (
	testAgentA = "agt_test_agent_a"
	testAgentB = "agt_test_agent_b"
)

var testNow = time.Date(2026, 1, 2, 3, 4, 5, 123456789, time.UTC)

func newTestService(store Store) *Service {
	return New(store, Options{Domain: "agtim.xyz"})
}

func TestClaimNewAndIdempotent(t *testing.T) {
	store := newFakeStore(testNow)
	svc := newTestService(store)
	ctx := context.Background()

	mailbox, err := svc.Claim(ctx, testAgentA, "  clink-test  ")
	if err != nil {
		t.Fatalf("Claim: %v", err)
	}
	if mailbox.Address != "clink-test@agtim.xyz" || mailbox.Prefix != "clink-test" || mailbox.Domain != "agtim.xyz" {
		t.Fatalf("unexpected mailbox: %#v", mailbox)
	}
	if !mailbox.CreatedAt.Equal(testNow) {
		t.Fatalf("CreatedAt = %v, want %v", mailbox.CreatedAt, testNow)
	}
	if mailbox.ID == uuid.Nil {
		t.Fatal("Claim did not return a mailbox id")
	}

	again, err := svc.Claim(ctx, testAgentA, "clink-test")
	if err != nil {
		t.Fatalf("idempotent Claim: %v", err)
	}
	if again.ID != mailbox.ID || again.Address != mailbox.Address || !again.CreatedAt.Equal(mailbox.CreatedAt) {
		t.Fatalf("idempotent Claim returned %#v, want %#v", again, mailbox)
	}
	if len(store.mailboxes) != 1 {
		t.Fatalf("mailbox count = %d, want 1", len(store.mailboxes))
	}
}

func TestClaimRejectsDifferentPrefixForSameAgent(t *testing.T) {
	store := newFakeStore(testNow)
	svc := newTestService(store)
	ctx := context.Background()

	if _, err := svc.Claim(ctx, testAgentA, "clink-test"); err != nil {
		t.Fatalf("Claim: %v", err)
	}
	_, err := svc.Claim(ctx, testAgentA, "other-prefix")
	domainErr := requireServiceError(t, err, CodeAlreadyExists, "prefix")
	if !strings.Contains(domainErr.Message, "one mailbox") {
		t.Errorf("conflict message = %q, should explain the one-mailbox rule", domainErr.Message)
	}
	if got := store.mailboxes[testAgentA].Prefix; got != "clink-test" {
		t.Errorf("existing mailbox changed prefix to %q", got)
	}
}

func TestClaimRejectsAddressOwnedByAnotherAgent(t *testing.T) {
	store := newFakeStore(testNow)
	svc := newTestService(store)
	ctx := context.Background()

	if _, err := svc.Claim(ctx, testAgentA, "shared-prefix"); err != nil {
		t.Fatalf("Claim A: %v", err)
	}
	_, err := svc.Claim(ctx, testAgentB, "shared-prefix")
	domainErr := requireServiceError(t, err, CodeAlreadyExists, "prefix")
	if !strings.Contains(domainErr.Message, "already claimed") {
		t.Errorf("conflict message = %q", domainErr.Message)
	}
	if _, exists := store.mailboxes[testAgentB]; exists {
		t.Fatal("conflicting Claim created a mailbox for the second agent")
	}
}

func TestClaimInvalidAgentAndPrefix(t *testing.T) {
	store := newFakeStore(testNow)
	svc := newTestService(store)
	ctx := context.Background()

	_, err := svc.Claim(ctx, "bad-agent", "clink-test")
	requireServiceError(t, err, CodeInvalidArgument, "agent_id")
	_, err = svc.Claim(ctx, testAgentA, "admin")
	requireServiceError(t, err, CodeInvalidArgument, "prefix")
	if len(store.mailboxes) != 0 {
		t.Fatal("invalid claims must not create mailboxes")
	}
}

func TestClaimRaceFallsBackToExistingMailbox(t *testing.T) {
	existing := Mailbox{
		ID:        uuid.New(),
		AgentID:   testAgentA,
		Address:   "clink-test@agtim.xyz",
		Prefix:    "clink-test",
		Domain:    "agtim.xyz",
		CreatedAt: testNow.Add(-time.Hour),
	}
	store := newFakeStore(testNow)
	calls := 0
	store.getMailboxFn = func(context.Context, string) (Mailbox, bool, error) {
		calls++
		if calls == 1 {
			return Mailbox{}, false, nil
		}
		return existing, true, nil
	}
	store.insertMailboxFn = func(context.Context, Mailbox) (Mailbox, bool, error) {
		return Mailbox{}, false, nil
	}
	svc := newTestService(store)

	mailbox, err := svc.Claim(context.Background(), testAgentA, "clink-test")
	if err != nil {
		t.Fatalf("Claim: %v", err)
	}
	if mailbox.ID != existing.ID || calls != 2 {
		t.Fatalf("race fallback returned %#v after %d lookups, want existing after 2", mailbox, calls)
	}
}

func TestClaimRaceFallsBackToDifferentPrefixConflict(t *testing.T) {
	existing := Mailbox{
		ID:        uuid.New(),
		AgentID:   testAgentA,
		Address:   "existing-prefix@agtim.xyz",
		Prefix:    "existing-prefix",
		Domain:    "agtim.xyz",
		CreatedAt: testNow,
	}
	store := newFakeStore(testNow)
	calls := 0
	store.getMailboxFn = func(context.Context, string) (Mailbox, bool, error) {
		calls++
		if calls == 1 {
			return Mailbox{}, false, nil
		}
		return existing, true, nil
	}
	store.insertMailboxFn = func(context.Context, Mailbox) (Mailbox, bool, error) {
		return Mailbox{}, false, nil
	}
	svc := newTestService(store)

	_, err := svc.Claim(context.Background(), testAgentA, "clink-test")
	requireServiceError(t, err, CodeAlreadyExists, "prefix")
}

func TestGetMailboxNotFoundMessage(t *testing.T) {
	store := newFakeStore(testNow)
	svc := newTestService(store)

	_, err := svc.GetMailbox(context.Background(), testAgentA)
	domainErr := requireServiceError(t, err, CodeNotFound, "")
	if domainErr.Message != "mailbox not claimed" {
		t.Fatalf("message = %q, want %q", domainErr.Message, "mailbox not claimed")
	}
}

func TestGetMailboxReturnsClaimedMailbox(t *testing.T) {
	store := newFakeStore(testNow)
	svc := newTestService(store)
	seeded := store.seedMailbox(testAgentA, "clink-test")

	got, err := svc.GetMailbox(context.Background(), testAgentA)
	if err != nil {
		t.Fatalf("GetMailbox: %v", err)
	}
	if got.ID != seeded.ID || got.Address != seeded.Address {
		t.Fatalf("GetMailbox = %#v, want %#v", got, seeded)
	}
}

func TestListInboxValidatesOptions(t *testing.T) {
	store := newFakeStore(testNow)
	svc := newTestService(store)
	store.seedMailbox(testAgentA, "clink-test")
	ctx := context.Background()

	for _, limit := range []string{"abc", "0", "51", "-1", "1.5", " 5", "5 "} {
		_, err := svc.ListInbox(ctx, testAgentA, InboxQuery{Limit: limit})
		requireServiceError(t, err, CodeInvalidArgument, "limit")
	}
	for _, cursor := range []string{"not-a-cursor", encodeCursor(0), "bm90LWEtY3Vyc29y"} {
		_, err := svc.ListInbox(ctx, testAgentA, InboxQuery{Cursor: cursor})
		requireServiceError(t, err, CodeInvalidArgument, "cursor")
	}
	for _, unread := range []string{"1", "yes", "t", "true "} {
		_, err := svc.ListInbox(ctx, testAgentA, InboxQuery{UnreadOnly: unread})
		requireServiceError(t, err, CodeInvalidArgument, "unread_only")
	}
	if len(store.listCalls) != 0 {
		t.Fatalf("invalid queries reached the store %d time(s)", len(store.listCalls))
	}

	page, err := svc.ListInbox(ctx, testAgentA, InboxQuery{Limit: "50", UnreadOnly: "TRUE"})
	if err != nil {
		t.Fatalf("valid options rejected: %v", err)
	}
	if len(page.Messages) != 0 || page.NextCursor != "" {
		t.Fatalf("unexpected empty page: %#v", page)
	}
	if len(store.listCalls) != 1 || store.listCalls[0].limit != 50 || !store.listCalls[0].unreadOnly {
		t.Fatalf("store call = %#v", store.listCalls)
	}
}

func TestListInboxRequiresMailbox(t *testing.T) {
	store := newFakeStore(testNow)
	svc := newTestService(store)

	_, err := svc.ListInbox(context.Background(), testAgentA, InboxQuery{})
	domainErr := requireServiceError(t, err, CodeNotFound, "")
	if domainErr.Message != "mailbox not claimed" {
		t.Fatalf("message = %q", domainErr.Message)
	}
}

func TestListInboxCursorOrderingReadStateAndVisibility(t *testing.T) {
	store := newFakeStore(testNow)
	svc := newTestService(store)
	ctx := context.Background()
	mailboxA := store.seedMailbox(testAgentA, "clink-test")
	mailboxB := store.seedMailbox(testAgentB, "other-prefix")
	msgB := store.seedMessage(mailboxB.ID, Message{Subject: "foreign", To: []string{mailboxB.Address}, TextBody: "foreign body"})

	var ids []uuid.UUID
	for i := 1; i <= 5; i++ {
		message := Message{
			FromAddress: "sender@example.com",
			FromName:    "Sender",
			To:          []string{mailboxA.Address},
			Subject:     fmt.Sprintf("m%d", i),
			TextBody:    fmt.Sprintf("body-%d", i),
		}
		if i == 4 {
			message.Attachments = []Attachment{{Filename: "a.txt", ContentType: "text/plain", Size: 3}}
		}
		seeded := store.seedMessage(mailboxA.ID, message)
		ids = append(ids, seeded.ID)
	}

	page1, err := svc.ListInbox(ctx, testAgentA, InboxQuery{Limit: "2"})
	if err != nil {
		t.Fatalf("page 1: %v", err)
	}
	if got := subjectList(page1.Messages); got != "m5,m4" {
		t.Fatalf("page 1 subjects = %s", got)
	}
	if page1.NextCursor == "" {
		t.Fatal("page 1 next_cursor is empty")
	}
	// msgB was seeded first (seq 1), so A's messages have seq 2..6. Page 1
	// returns m5 (seq 6) and m4 (seq 5); the cursor points at the last returned
	// row so the next page uses mail_seq < 5.
	if seq, err := decodeCursor(page1.NextCursor); err != nil || seq != 5 {
		t.Fatalf("page 1 cursor seq = %d, %v; want 5", seq, err)
	}
	if !page1.Messages[1].HasAttachments || page1.Messages[0].HasAttachments {
		t.Fatalf("has_attachments flags = %v, %v", page1.Messages[0].HasAttachments, page1.Messages[1].HasAttachments)
	}
	if page1.Messages[0].ReadAt != nil {
		t.Fatal("new message reported as read")
	}
	for _, item := range page1.Messages {
		if item.ID == msgB.ID || item.Subject == "foreign" {
			t.Fatal("inbox leaked another mailbox's message")
		}
	}

	page2, err := svc.ListInbox(ctx, testAgentA, InboxQuery{Limit: "2", Cursor: page1.NextCursor})
	if err != nil {
		t.Fatalf("page 2: %v", err)
	}
	if got := subjectList(page2.Messages); got != "m3,m2" {
		t.Fatalf("page 2 subjects = %s", got)
	}
	page3, err := svc.ListInbox(ctx, testAgentA, InboxQuery{Limit: "2", Cursor: page2.NextCursor})
	if err != nil {
		t.Fatalf("page 3: %v", err)
	}
	if got := subjectList(page3.Messages); got != "m1" {
		t.Fatalf("page 3 subjects = %s", got)
	}
	if page3.NextCursor != "" {
		t.Fatalf("last page next_cursor = %q, want empty", page3.NextCursor)
	}
	if len(store.listCalls) != 3 {
		t.Fatalf("list calls = %#v", store.listCalls)
	}
	if store.listCalls[0].mailboxID != mailboxA.ID || store.listCalls[1].beforeSeq != 5 || store.listCalls[2].beforeSeq != 3 {
		t.Fatalf("store list calls = %#v", store.listCalls)
	}

	// Reading m3 marks only A's copy. unread_only must then omit it while B's
	// copy remains untouched and invisible to A.
	if _, err := svc.GetMessage(ctx, testAgentA, ExternalMessageID(ids[2])); err != nil {
		t.Fatalf("GetMessage: %v", err)
	}
	unread, err := svc.ListInbox(ctx, testAgentA, InboxQuery{Limit: "50", UnreadOnly: "true"})
	if err != nil {
		t.Fatalf("unread list: %v", err)
	}
	if got := subjectList(unread.Messages); got != "m5,m4,m2,m1" {
		t.Fatalf("unread subjects = %s", got)
	}
	all, err := svc.ListInbox(ctx, testAgentA, InboxQuery{Limit: "50"})
	if err != nil {
		t.Fatalf("all list: %v", err)
	}
	for _, item := range all.Messages {
		if item.Subject == "m3" && item.ReadAt == nil {
			t.Fatal("read message still has nil read_at in inbox list")
		}
	}
	foreign, err := svc.ListInbox(ctx, testAgentB, InboxQuery{Limit: "50"})
	if err != nil {
		t.Fatalf("foreign list: %v", err)
	}
	if len(foreign.Messages) != 1 || foreign.Messages[0].ReadAt != nil {
		t.Fatalf("other mailbox state changed: %#v", foreign.Messages)
	}
	// The default limit is 20.
	store.listCalls = nil
	if _, err := svc.ListInbox(ctx, testAgentA, InboxQuery{}); err != nil {
		t.Fatalf("default limit: %v", err)
	}
	if len(store.listCalls) != 1 || store.listCalls[0].limit != defaultInboxLimit {
		t.Fatalf("default limit call = %#v", store.listCalls)
	}
}

func TestListInboxNextCursorOnlyWhenMore(t *testing.T) {
	store := newFakeStore(testNow)
	svc := newTestService(store)
	ctx := context.Background()
	mailbox := store.seedMailbox(testAgentA, "clink-test")
	for i := 0; i < 4; i++ {
		store.seedMessage(mailbox.ID, Message{Subject: fmt.Sprintf("m%d", i)})
	}
	page1, err := svc.ListInbox(ctx, testAgentA, InboxQuery{Limit: "2"})
	if err != nil {
		t.Fatalf("page 1: %v", err)
	}
	if page1.NextCursor == "" {
		t.Fatal("expected a next cursor with 4 messages and limit 2")
	}
	page2, err := svc.ListInbox(ctx, testAgentA, InboxQuery{Limit: "2", Cursor: page1.NextCursor})
	if err != nil {
		t.Fatalf("page 2: %v", err)
	}
	if len(page2.Messages) != 2 || page2.NextCursor != "" {
		t.Fatalf("exact last page = %#v, want 2 messages and empty next_cursor", page2)
	}
}

func TestGetMessageMarksReadAndIsolatesMailboxes(t *testing.T) {
	store := newFakeStore(testNow)
	svc := newTestService(store)
	ctx := context.Background()
	mailboxA := store.seedMailbox(testAgentA, "clink-test")
	mailboxB := store.seedMailbox(testAgentB, "other-prefix")
	msgA := store.seedMessage(mailboxA.ID, Message{Subject: "mine", To: []string{mailboxA.Address}, TextBody: "mine"})
	msgB := store.seedMessage(mailboxB.ID, Message{Subject: "theirs", To: []string{mailboxB.Address}, TextBody: "theirs"})

	// A cannot read B's message, an unknown UUID, or a malformed id. None of
	// those probes may mark B's message read.
	for _, rawID := range []string{
		ExternalMessageID(msgB.ID),
		ExternalMessageID(uuid.New()),
		"msg_not-a-uuid",
		"not-a-message-id",
	} {
		_, err := svc.GetMessage(ctx, testAgentA, rawID)
		domainErr := requireServiceError(t, err, CodeNotFound, "")
		if domainErr.Message != "message not found" {
			t.Fatalf("GetMessage(%q) message = %q", rawID, domainErr.Message)
		}
	}
	if store.messages[mailboxB.ID][0].message.ReadAt != nil {
		t.Fatal("probing B's message marked it read")
	}

	first, err := svc.GetMessage(ctx, testAgentA, ExternalMessageID(msgA.ID))
	if err != nil {
		t.Fatalf("GetMessage own: %v", err)
	}
	if first.ReadAt == nil || !first.ReadAt.Equal(testNow) {
		t.Fatalf("ReadAt = %v, want %v", first.ReadAt, testNow)
	}
	if first.ID != msgA.ID {
		t.Fatalf("message id = %v, want %v", first.ID, msgA.ID)
	}
	second, err := svc.GetMessage(ctx, testAgentA, "msg_"+msgA.ID.String())
	if err != nil {
		t.Fatalf("hyphenated GetMessage: %v", err)
	}
	if second.ReadAt == nil || !second.ReadAt.Equal(*first.ReadAt) {
		t.Fatalf("second read changed read_at: %v -> %v", first.ReadAt, second.ReadAt)
	}

	// An Agent without a mailbox still gets the generic message-not-found
	// error for a valid id.
	msgC := store.seedMessage(uuid.New(), Message{Subject: "orphan"})
	if _, err := svc.GetMessage(ctx, "agt_no_mailbox_yet", ExternalMessageID(msgC.ID)); err == nil {
		t.Fatal("expected not found for agent without mailbox")
	} else {
		requireServiceError(t, err, CodeNotFound, "")
	}

	// Two probes carry parseable ids and reach the mailbox-scoped store method
	// (B's id and an unknown id); both return not found because the fake, like
	// the SQL adapter, scopes lookup by mailbox_id.
	if len(store.markReadCalls) != 4 {
		t.Fatalf("MarkReadAndGet calls = %d, want 4", len(store.markReadCalls))
	}
}

func TestInboundRoutesToClaimedMailboxesAndIgnoresOthers(t *testing.T) {
	store := newFakeStore(testNow)
	svc := newTestService(store)
	ctx := context.Background()
	mailboxA := store.seedMailbox(testAgentA, "alice")
	mailboxB := store.seedMailbox(testAgentB, "bob")

	pdf := []byte("%PDF-1.4 fake attachment")
	raw := inboundMultipartRaw(
		"Alice@AGTIM.XYZ, missing@agtim.xyz, outsider@example.com",
		"Bob@agtim.xyz, ALICE@agtim.xyz",
		"Body text",
		pdf,
	)
	result, err := svc.Inbound(ctx, raw)
	if err != nil {
		t.Fatalf("Inbound: %v", err)
	}
	if result.Delivered != 2 || result.Ignored != 2 {
		t.Fatalf("result = %+v, want delivered=2 ignored=2", result)
	}
	if len(store.deliveries) != 1 {
		t.Fatalf("deliveries = %d, want 1 transaction", len(store.deliveries))
	}
	delivery := store.deliveries[0]
	if len(delivery.mailboxIDs) != 2 || delivery.mailboxIDs[0] != mailboxA.ID || delivery.mailboxIDs[1] != mailboxB.ID {
		t.Fatalf("delivery mailbox ids = %v, want [%v %v]", delivery.mailboxIDs, mailboxA.ID, mailboxB.ID)
	}
	message := delivery.message
	if !bytes.Equal(message.Raw, raw) {
		t.Fatal("stored raw MIME differs from the original bytes")
	}
	if message.Subject != "inbound test" || message.MessageIDHeader != "<multi@example.com>" {
		t.Fatalf("subject/message-id = %q / %q", message.Subject, message.MessageIDHeader)
	}
	if message.FromAddress != "Sender@Example.COM" || message.FromName != "Sender" {
		t.Fatalf("from = %q <%q>", message.FromName, message.FromAddress)
	}
	wantTo := []string{"alice@agtim.xyz", "missing@agtim.xyz", "outsider@example.com"}
	wantCc := []string{"bob@agtim.xyz", "alice@agtim.xyz"}
	if fmt.Sprint(message.To) != fmt.Sprint(wantTo) || fmt.Sprint(message.Cc) != fmt.Sprint(wantCc) {
		t.Fatalf("to/cc = %v / %v", message.To, message.Cc)
	}
	if message.TextBody != "Body text" || message.Snippet != "Body text" {
		t.Fatalf("text/snippet = %q / %q", message.TextBody, message.Snippet)
	}
	if len(message.Attachments) != 1 {
		t.Fatalf("attachments = %#v", message.Attachments)
	}
	attachment := message.Attachments[0]
	if attachment.Filename != "report.pdf" || attachment.ContentType != "application/pdf" || attachment.Size != int64(len(pdf)) {
		t.Fatalf("attachment = %#v", attachment)
	}
	if message.Headers["Subject"] == nil {
		t.Fatal("headers were not preserved")
	}

	// Both mailboxes have a copy, with independent read state at the service
	// boundary.
	for _, mailbox := range []Mailbox{mailboxA, mailboxB} {
		page, err := svc.ListInbox(ctx, mailbox.AgentID, InboxQuery{})
		if err != nil {
			t.Fatalf("ListInbox(%s): %v", mailbox.AgentID, err)
		}
		if len(page.Messages) != 1 || page.Messages[0].Subject != "inbound test" || !page.Messages[0].HasAttachments {
			t.Fatalf("mailbox %s inbox = %#v", mailbox.AgentID, page.Messages)
		}
	}
	alicePage, err := svc.ListInbox(ctx, testAgentA, InboxQuery{})
	if err != nil {
		t.Fatalf("ListInbox A: %v", err)
	}
	if _, err := svc.GetMessage(ctx, testAgentA, ExternalMessageID(alicePage.Messages[0].ID)); err != nil {
		t.Fatalf("read A copy: %v", err)
	}
	bobPage, err := svc.ListInbox(ctx, testAgentB, InboxQuery{UnreadOnly: "true"})
	if err != nil {
		t.Fatalf("ListInbox B unread: %v", err)
	}
	if len(bobPage.Messages) != 1 {
		t.Fatal("reading A's copy affected B's unread state")
	}
}

func TestInboundCountsOnlyUnresolvedRecipientsAsIgnored(t *testing.T) {
	store := newFakeStore(testNow)
	svc := newTestService(store)
	ctx := context.Background()
	store.seedMailbox(testAgentA, "alice")

	raw := []byte(strings.Join([]string{
		"From: sender@example.com",
		"To: nobody@agtim.xyz, someone@example.com, nobody@agtim.xyz",
		"Cc: Nobody@AGTIM.XYZ",
		"Subject: unknown recipients",
		"",
		"body",
	}, "\r\n"))
	result, err := svc.Inbound(ctx, raw)
	if err != nil {
		t.Fatalf("Inbound: %v", err)
	}
	if result.Delivered != 0 || result.Ignored != 2 {
		t.Fatalf("result = %+v, want delivered=0 ignored=2", result)
	}
	if len(store.deliveries) != 0 {
		t.Fatalf("deliveries = %d, want 0", len(store.deliveries))
	}
}

func TestInboundNoRecipientsIsAcceptedWithoutWrite(t *testing.T) {
	store := newFakeStore(testNow)
	svc := newTestService(store)
	store.seedMailbox(testAgentA, "alice")

	raw := []byte("From: sender@example.com\r\nSubject: no recipients\r\n\r\nbody")
	result, err := svc.Inbound(context.Background(), raw)
	if err != nil {
		t.Fatalf("Inbound: %v", err)
	}
	if result.Delivered != 0 || result.Ignored != 0 {
		t.Fatalf("result = %+v, want 0/0", result)
	}
	if len(store.deliveries) != 0 {
		t.Fatal("mail without recipients must not write messages")
	}
}

func TestInboundMalformedBodyStillDelivers(t *testing.T) {
	store := newFakeStore(testNow)
	svc := newTestService(store)
	store.seedMailbox(testAgentA, "alice")

	raw := []byte(strings.Join([]string{
		"From: sender@example.com",
		"To: alice@agtim.xyz",
		"Subject: malformed body",
		"Content-Type: multipart/mixed; boundary=missing",
		"",
		"this is not multipart at all",
	}, "\r\n"))
	result, err := svc.Inbound(context.Background(), raw)
	if err != nil {
		t.Fatalf("Inbound: %v", err)
	}
	if result.Delivered != 1 || result.Ignored != 0 {
		t.Fatalf("result = %+v, want 1/0", result)
	}
	if len(store.deliveries) != 1 || store.deliveries[0].message.Subject != "malformed body" {
		t.Fatalf("deliveries = %#v", store.deliveries)
	}
	if !bytes.Equal(store.deliveries[0].message.Raw, raw) {
		t.Fatal("malformed body raw bytes were not preserved")
	}
}

func TestInboundUnreadableHeadersReturnsInvalidArgument(t *testing.T) {
	store := newFakeStore(testNow)
	svc := newTestService(store)
	store.seedMailbox(testAgentA, "alice")

	_, err := svc.Inbound(context.Background(), []byte("not a header line\r\n\r\nbody"))
	domainErr := requireServiceError(t, err, CodeInvalidArgument, "")
	if domainErr.Message != "unable to parse message headers" {
		t.Fatalf("message = %q", domainErr.Message)
	}
	if len(store.deliveries) != 0 {
		t.Fatal("unreadable headers must not deliver")
	}
}

func TestInboundStoreFailureSurfaces(t *testing.T) {
	store := newFakeStore(testNow)
	svc := newTestService(store)
	store.seedMailbox(testAgentA, "alice")
	store.insertMessagesErr = errors.New("insert failed")

	raw := []byte("From: sender@example.com\r\nTo: alice@agtim.xyz\r\nSubject: x\r\n\r\nbody")
	if _, err := svc.Inbound(context.Background(), raw); err == nil {
		t.Fatal("expected store error")
	} else {
		var domainErr *Error
		if errors.As(err, &domainErr) {
			t.Fatalf("store error must not masquerade as a domain error: %v", err)
		}
	}
}

func inboundMultipartRaw(to, cc, body string, attachment []byte) []byte {
	const boundary = "svc-boundary"
	lines := []string{
		"From: Sender <Sender@Example.COM>",
		"To: " + to,
		"Cc: " + cc,
		"Subject: inbound test",
		"Message-ID: <multi@example.com>",
		"MIME-Version: 1.0",
		`Content-Type: multipart/mixed; boundary="svc-boundary"`,
		"",
		"--" + boundary,
		"Content-Type: text/plain; charset=utf-8",
		"Content-Transfer-Encoding: base64",
		"",
		base64.StdEncoding.EncodeToString([]byte(body)),
		"--" + boundary,
		"Content-Type: application/pdf",
		`Content-Disposition: attachment; filename="report.pdf"`,
		"Content-Transfer-Encoding: base64",
		"",
		base64.StdEncoding.EncodeToString(attachment),
		"--" + boundary + "--",
		"",
	}
	return []byte(strings.Join(lines, "\r\n"))
}

func subjectList(messages []InboxMessage) string {
	subjects := make([]string, 0, len(messages))
	for _, message := range messages {
		subjects = append(subjects, message.Subject)
	}
	return strings.Join(subjects, ",")
}
