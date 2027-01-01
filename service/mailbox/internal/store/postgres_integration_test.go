//go:build integration

package store

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/wujunhui99/agents_im/service/mailbox/internal/service"
)

// TestPostgresStoreEndToEnd is the opt-in PostgreSQL integration test. It is
// excluded from the default test build by the integration build tag and skips
// unless MAILBOX_TEST_DATABASE_URL points at a disposable database that already
// has migrations 044_mailbox.sql, 045_mailboxes_quota.sql,
// 047_mailbox_organizations.sql and 048_mailbox_free_quota_three.sql applied.
// It never
// reads DATABASE_URL, so a// normal service environment cannot be used accidentally.
func TestPostgresStoreEndToEnd(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("MAILBOX_TEST_DATABASE_URL"))
	if dsn == "" {
		t.Skip("MAILBOX_TEST_DATABASE_URL is not set; skipping PostgreSQL integration test")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	postgres, err := NewPostgresStore(ctx, dsn)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(postgres.Close)

	nonce := strings.ReplaceAll(uuid.NewString(), "-", "")[:16]
	const domain = "agenticim.xyz"
	agentA := "agt_it_a_" + nonce
	agentB := "agt_it_b_" + nonce
	agentC := "agt_it_c_" + nonce
	prefixA := "ita-" + nonce
	prefixA2 := "itb-" + nonce
	prefixB := "itb-" + nonce
	prefixA3 := "itc-" + nonce
	prefixA4 := "itd-" + nonce
	prefixA5 := "ite-" + nonce
	const secondDomain = "agtsi.xyz"
	const thirdDomain = "agtrsi.xyz"
	const paidDomain = "agtim.io"
	t.Cleanup(func() {
		cleanupCtx, cancelCleanup := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancelCleanup()
		agents := []string{agentA, agentB, agentC}
		if _, err := postgres.pool.Exec(cleanupCtx,
			`delete from mail.mailboxes where owner_account_id = any($1::text[])`, agents,
		); err != nil {
			t.Logf("cleanup integration mailboxes: %v", err)
		}
		if _, err := postgres.pool.Exec(cleanupCtx,
			`delete from mail.quota_grants where owner_account_id = any($1::text[])`, agents,
		); err != nil {
			t.Logf("cleanup integration grants: %v", err)
		}
		if _, err := postgres.pool.Exec(cleanupCtx,
			`delete from mail.quota_subjects where owner_account_id = any($1::text[])`, agents,
		); err != nil {
			t.Logf("cleanup integration quota subjects: %v", err)
		}
	})

	current := time.Now().UTC()
	svc := service.New(postgres, service.Options{
		Domain:         paidDomain,
		AllowedDomains: []string{paidDomain, domain, secondDomain, thirdDomain},
		DefaultDomain:  domain,
		FreeQuota:      3,
		Now:            func() time.Time { return current },
	})
	claimA, err := svc.Claim(ctx, agentA, prefixA, "")
	if err != nil {
		t.Fatalf("Claim A: %v", err)
	}
	mailboxA := claimA.Mailbox
	if mailboxA.ID == uuid.Nil || mailboxA.Address != prefixA+"@"+domain || mailboxA.CreatedAt.IsZero() {
		t.Fatalf("unexpected mailbox A: %#v", mailboxA)
	}
	if !mailboxA.IsPrimary || mailboxA.Status != service.MailboxStatusActive ||
		claimA.Quota.BaseQuantity != 3 || claimA.Quota.UsedQuantity != 1 || claimA.Quota.AvailableQuantity != 2 {
		t.Fatalf("first claim A = %#v", claimA)
	}
	if again, err := svc.Claim(ctx, agentA, prefixA, domain); err != nil || again.Mailbox.ID != mailboxA.ID || again.Quota.UsedQuantity != 1 {
		t.Fatalf("idempotent claim = %#v, %v; want id %v", again, err, mailboxA.ID)
	}
	// A second mailbox on another free suffix consumes the second free slot.
	claimA2, err := svc.Claim(ctx, agentA, prefixA2, secondDomain)
	if err != nil {
		t.Fatalf("Claim A second mailbox: %v", err)
	}
	if claimA2.Mailbox.IsPrimary || claimA2.Mailbox.Domain != secondDomain ||
		claimA2.Mailbox.Status != service.MailboxStatusActive ||
		claimA2.Quota.UsedQuantity != 2 || claimA2.Quota.AvailableQuantity != 1 {
		t.Fatalf("second claim A = %#v", claimA2)
	}
	// The third free suffix consumes the third and final free slot.
	claimA3, err := svc.Claim(ctx, agentA, prefixA3, thirdDomain)
	if err != nil {
		t.Fatalf("Claim A third free suffix: %v", err)
	}
	if claimA3.Quota.UsedQuantity != 3 || claimA3.Quota.AvailableQuantity != 0 ||
		claimA3.Quota.ClaimCapacity != 3 || claimA3.Quota.ServiceCapacity != 3 {
		t.Fatalf("third free claim A = %#v", claimA3)
	}
	// A duplicate suffix and paid-only agtim.io both need purchased capacity.
	if _, err := svc.Claim(ctx, agentA, prefixA4, ""); !integrationError(err, service.CodeQuotaExceeded, "domain") {
		t.Fatalf("duplicate suffix claim error = %v", err)
	}
	if _, err := svc.Claim(ctx, agentA, prefixA4, paidDomain); !integrationError(err, service.CodeQuotaExceeded, "domain") {
		t.Fatalf("paid-only domain claim error = %v", err)
	}
	// A domain outside the allow-list is rejected for new claims.
	if _, err := svc.Claim(ctx, agentB, prefixB, "not-allowed.example"); !integrationError(err, service.CodeInvalidArgument, "domain") {
		t.Fatalf("disallowed domain claim error = %v", err)
	}
	claimB, err := svc.Claim(ctx, agentB, prefixB, "")
	if err != nil {
		t.Fatalf("Claim B: %v", err)
	}
	mailboxB := claimB.Mailbox
	if _, err := svc.Claim(ctx, agentC, prefixA, ""); !integrationError(err, service.CodeAlreadyExists, "prefix") {
		t.Fatalf("cross-agent address conflict error = %v", err)
	}

	initialSubject := "IT inbound " + nonce
	bodyText := "Integration body text"
	attachment := []byte("fake attachment bytes for integration test")
	raw := integrationInboundRaw(
		strings.ToUpper(mailboxA.Address)+", nobody-"+nonce+"@"+domain+", outsider@example.com",
		mailboxB.Address+", "+strings.ToUpper(mailboxA.Address),
		initialSubject,
		nonce,
		bodyText,
		attachment,
	)
	result, err := svc.Inbound(ctx, raw)
	if err != nil {
		t.Fatalf("Inbound: %v", err)
	}
	if result.Delivered != 2 || result.Ignored != 2 {
		t.Fatalf("Inbound result = %+v, want delivered=2 ignored=2", result)
	}

	// Verify the bytes and metadata actually landed in PostgreSQL through the
	// JSONB and BYTEA columns.
	var (
		rawStored      []byte
		rawSize        int
		subject        string
		snippet        string
		direction      string
		attachmentsRaw []byte
		headersRaw     []byte
		toRaw          []byte
		ccRaw          []byte
		readAt         *time.Time
	)
	if err := postgres.pool.QueryRow(ctx, `
select raw_mime, raw_size_bytes, subject, snippet, direction,
       attachments, headers, to_addresses, cc_addresses, read_at
from mail.mail_messages
where mailbox_id = $1`, mailboxA.ID).Scan(
		&rawStored,
		&rawSize,
		&subject,
		&snippet,
		&direction,
		&attachmentsRaw,
		&headersRaw,
		&toRaw,
		&ccRaw,
		&readAt,
	); err != nil {
		t.Fatalf("query stored message: %v", err)
	}
	if !bytes.Equal(rawStored, raw) {
		t.Fatal("raw_mime differs from the signed request bytes")
	}
	if rawSize != len(raw) {
		t.Fatalf("raw_size_bytes = %d, want %d", rawSize, len(raw))
	}
	if subject != initialSubject || direction != "inbound" || snippet != bodyText {
		t.Fatalf("stored subject/direction/snippet = %q/%q/%q", subject, direction, snippet)
	}
	if readAt != nil {
		t.Fatalf("new message read_at = %v, want null", readAt)
	}
	var storedAttachments []service.Attachment
	if err := json.Unmarshal(attachmentsRaw, &storedAttachments); err != nil {
		t.Fatalf("decode stored attachments: %v", err)
	}
	if len(storedAttachments) != 1 || storedAttachments[0].Filename != "report.pdf" ||
		storedAttachments[0].ContentType != "application/pdf" ||
		storedAttachments[0].Size != int64(len(attachment)) {
		t.Fatalf("stored attachments = %#v", storedAttachments)
	}
	var storedHeaders map[string][]string
	if err := json.Unmarshal(headersRaw, &storedHeaders); err != nil {
		t.Fatalf("decode stored headers: %v", err)
	}
	if len(storedHeaders["Subject"]) == 0 {
		t.Fatalf("stored headers lost Subject: %#v", storedHeaders)
	}
	var storedTo, storedCc []string
	if err := json.Unmarshal(toRaw, &storedTo); err != nil {
		t.Fatalf("decode stored to: %v", err)
	}
	if err := json.Unmarshal(ccRaw, &storedCc); err != nil {
		t.Fatalf("decode stored cc: %v", err)
	}
	if len(storedTo) != 3 || storedTo[0] != mailboxA.Address || len(storedCc) != 2 || storedCc[0] != mailboxB.Address {
		t.Fatalf("stored to/cc = %v / %v", storedTo, storedCc)
	}

	// Add three messages only to A so pagination and mailbox isolation are
	// exercised on real mail_seq ordering.
	for i := 0; i < 3; i++ {
		simple := []byte(fmt.Sprintf(
			"From: sender@example.com\r\nTo: %s\r\nSubject: page-%d %s\r\n\r\npage body %d",
			mailboxA.Address, i, nonce, i,
		))
		delivered, err := svc.Inbound(ctx, simple)
		if err != nil {
			t.Fatalf("Inbound page %d: %v", i, err)
		}
		if delivered.Delivered != 1 || delivered.Ignored != 0 {
			t.Fatalf("Inbound page %d result = %+v", i, delivered)
		}
	}

	page1, err := svc.ListInbox(ctx, agentA, service.InboxQuery{Limit: "2"})
	if err != nil {
		t.Fatalf("ListInbox page 1: %v", err)
	}
	if len(page1.Messages) != 2 || page1.NextCursor == "" ||
		page1.Messages[0].Subject != "page-2 "+nonce ||
		page1.Messages[1].Subject != "page-1 "+nonce {
		t.Fatalf("page 1 = %#v", page1)
	}
	page2, err := svc.ListInbox(ctx, agentA, service.InboxQuery{Limit: "2", Cursor: page1.NextCursor})
	if err != nil {
		t.Fatalf("ListInbox page 2: %v", err)
	}
	if len(page2.Messages) != 2 || page2.NextCursor != "" ||
		page2.Messages[0].Subject != "page-0 "+nonce ||
		page2.Messages[1].Subject != initialSubject {
		t.Fatalf("page 2 = %#v", page2)
	}
	initialA := page2.Messages[1]
	if !initialA.HasAttachments || initialA.ReadAt != nil ||
		initialA.ID == uuid.Nil || initialA.Seq <= 0 {
		t.Fatalf("initial message projection = %#v", initialA)
	}

	pageB, err := svc.ListInbox(ctx, agentB, service.InboxQuery{Limit: "50"})
	if err != nil {
		t.Fatalf("ListInbox B: %v", err)
	}
	if len(pageB.Messages) != 1 || pageB.Messages[0].Subject != initialSubject || pageB.Messages[0].ReadAt != nil {
		t.Fatalf("B inbox = %#v", pageB.Messages)
	}
	initialB := pageB.Messages[0]

	// A cannot read B's message id, and that probe must not mark B's copy.
	if _, err := svc.GetMessage(ctx, agentA, service.ExternalMessageID(initialB.ID), ""); !integrationError(err, service.CodeNotFound, "") {
		t.Fatalf("cross-mailbox read error = %v", err)
	}
	if pageB, err := svc.ListInbox(ctx, agentB, service.InboxQuery{Limit: "50", UnreadOnly: "true"}); err != nil {
		t.Fatalf("B unread after probe: %v", err)
	} else if len(pageB.Messages) != 1 {
		t.Fatalf("B copy was marked read by A's probe: %#v", pageB.Messages)
	}

	readA, err := svc.GetMessage(ctx, agentA, service.ExternalMessageID(initialA.ID), "")
	if err != nil {
		t.Fatalf("GetMessage A: %v", err)
	}
	if readA.ReadAt == nil || readA.ID != initialA.ID ||
		readA.Subject != initialSubject || readA.TextBody != bodyText ||
		readA.Cc == nil || readA.FromAddress != "sender@example.com" {
		t.Fatalf("read message A = %#v", readA)
	}
	if len(readA.Attachments) != 1 || readA.Attachments[0].Filename != "report.pdf" {
		t.Fatalf("read attachments = %#v", readA.Attachments)
	}
	readAgain, err := svc.GetMessage(ctx, agentA, service.ExternalMessageID(initialA.ID), "")
	if err != nil {
		t.Fatalf("second GetMessage A: %v", err)
	}
	if readAgain.ReadAt == nil || !readAgain.ReadAt.Equal(*readA.ReadAt) {
		t.Fatalf("second read changed read_at: %v -> %v", readA.ReadAt, readAgain.ReadAt)
	}
	unreadA, err := svc.ListInbox(ctx, agentA, service.InboxQuery{Limit: "50", UnreadOnly: "true"})
	if err != nil {
		t.Fatalf("A unread: %v", err)
	}
	if len(unreadA.Messages) != 3 {
		t.Fatalf("A unread count = %d, want 3", len(unreadA.Messages))
	}
	for _, message := range unreadA.Messages {
		if message.Subject == initialSubject {
			t.Fatal("read message still appears under unread_only")
		}
	}
	readB, err := svc.GetMessage(ctx, agentB, service.ExternalMessageID(initialB.ID), "")
	if err != nil || readB.ReadAt == nil {
		t.Fatalf("GetMessage B = %#v, %v", readB, err)
	}
	rawB, err := svc.Inbound(ctx, raw)
	if err != nil || rawB.Delivered != 2 || rawB.Ignored != 2 {
		t.Fatalf("second inbound delivery = %+v, %v", rawB, err)
	}
	// The retry creates another copy (no webhook dedupe); this documents the
	// MVP behavior verified against PostgreSQL.
	allA, err := svc.ListInbox(ctx, agentA, service.InboxQuery{Limit: "50"})
	if err != nil {
		t.Fatalf("A all after retry: %v", err)
	}
	if len(allA.Messages) != 5 {
		t.Fatalf("A message count after retry = %d, want 5", len(allA.Messages))
	}

	// Paid grant: active capacity counts, retries are idempotent, conflicting
	// payloads never stack, and expired grants stop counting.
	grantRequest := service.GrantRequest{
		OwnerAccountID: agentA,
		Quantity:       1,
		Source:         "mailpay",
		OrderID:        "mord_" + nonce,
		OrderLineID:    "line_1",
		BuyerAccountID: "hum_integration_buyer",
		StartsAt:       current.Add(-time.Hour).Format(time.RFC3339),
		ExpiresAt:      current.Add(time.Hour).Format(time.RFC3339),
		IdempotencyKey: "it:grant:" + nonce,
	}
	granted, err := svc.CreateGrant(ctx, grantRequest)
	if err != nil {
		t.Fatalf("CreateGrant: %v", err)
	}
	if granted.Grant.GrantID == uuid.Nil || granted.Grant.Status != service.GrantStatusActive ||
		granted.Quota.BaseQuantity != 3 || granted.Quota.PurchasedQuantity != 1 ||
		granted.Quota.ServiceCapacity != 4 || granted.Quota.UsedQuantity != 3 || granted.Quota.AvailableQuantity != 1 {
		t.Fatalf("grant result = %#v", granted)
	}
	retried, err := svc.CreateGrant(ctx, grantRequest)
	if err != nil || retried.Grant.GrantID != granted.Grant.GrantID || retried.Quota.PurchasedQuantity != 1 {
		t.Fatalf("idempotent grant retry = %#v, %v", retried, err)
	}
	conflict := grantRequest
	conflict.Quantity = 2
	if _, err := svc.CreateGrant(ctx, conflict); !integrationError(err, service.CodeAlreadyExists, "idempotency_key") {
		t.Fatalf("conflicting grant error = %v", err)
	}
	expiredGrant := service.GrantRequest{
		OwnerAccountID: agentA,
		Quantity:       5,
		Source:         "mailpay",
		OrderID:        "mord_expired_" + nonce,
		OrderLineID:    "line_expired",
		BuyerAccountID: "hum_integration_buyer",
		StartsAt:       current.Add(-2 * time.Hour).Format(time.RFC3339),
		ExpiresAt:      current.Add(-time.Hour).Format(time.RFC3339),
		IdempotencyKey: "it:grant_expired:" + nonce,
	}
	if _, err := svc.CreateGrant(ctx, expiredGrant); err != nil {
		t.Fatalf("CreateGrant expired: %v", err)
	}
	// The active grant allows a paid-domain mailbox; the expired grant does not.
	claimA4, err := svc.Claim(ctx, agentA, prefixA4, paidDomain)
	if err != nil {
		t.Fatalf("Claim with active grant: %v", err)
	}
	if claimA4.Quota.UsedQuantity != 4 || claimA4.Quota.PurchasedQuantity != 1 ||
		claimA4.Quota.ServiceCapacity != 4 || claimA4.Quota.AvailableQuantity != 0 {
		t.Fatalf("quota after active grant claim = %#v", claimA4.Quota)
	}
	if _, err := svc.Claim(ctx, agentA, prefixA5, paidDomain); !integrationError(err, service.CodeQuotaExceeded, "domain") {
		t.Fatalf("over-capacity claim error = %v", err)
	}

	// Expire the active grant: capacity falls to the free base of 3 and the
	// newest mailbox becomes read-only while still counting as used.
	current = current.Add(2 * time.Hour)
	quota, err := svc.GetQuota(ctx, agentA)
	if err != nil {
		t.Fatalf("GetQuota after expiry: %v", err)
	}
	if quota.BaseQuantity != 3 || quota.PurchasedQuantity != 0 || quota.ServiceCapacity != 3 ||
		quota.ClaimCapacity != 3 || quota.UsedQuantity != 4 || quota.AvailableQuantity != 0 ||
		quota.OverQuota != 1 || len(quota.Grants) != 2 ||
		quota.Grants[0].Status != service.GrantStatusExpired || quota.Grants[1].Status != service.GrantStatusExpired {
		t.Fatalf("quota after expiry = %#v", quota)
	}
	list, err := svc.ListMailboxes(ctx, agentA)
	if err != nil {
		t.Fatalf("ListMailboxes after expiry: %v", err)
	}
	if len(list.Mailboxes) != 4 || !list.Mailboxes[0].IsPrimary ||
		list.Mailboxes[0].ID != mailboxA.ID ||
		list.Mailboxes[0].Status != service.MailboxStatusActive ||
		list.Mailboxes[1].Status != service.MailboxStatusActive ||
		list.Mailboxes[2].Status != service.MailboxStatusActive ||
		list.Mailboxes[3].Status != service.MailboxStatusReadOnly {
		t.Fatalf("mailboxes after expiry = %#v", list.Mailboxes)
	}
	readOnly := list.Mailboxes[3]
	readOnlyRaw := []byte(fmt.Sprintf(
		"From: sender@example.com\r\nTo: %s\r\nSubject: readonly %s\r\n\r\nbody",
		readOnly.Address, nonce,
	))
	result, err = svc.Inbound(ctx, readOnlyRaw)
	if err != nil {
		t.Fatalf("Inbound read-only: %v", err)
	}
	if result.Delivered != 1 || result.Ignored != 0 {
		t.Fatalf("read-only inbound result = %+v", result)
	}
	readOnlyPage, err := svc.ListInbox(ctx, agentA, service.InboxQuery{Limit: "50", MailboxID: readOnly.ID.String()})
	if err != nil || len(readOnlyPage.Messages) != 1 {
		t.Fatalf("read-only mailbox inbox = %#v, %v", readOnlyPage, err)
	}
	// The primary mailbox still receives mail.
	primaryRaw := []byte(fmt.Sprintf(
		"From: sender@example.com\r\nTo: %s\r\nSubject: active %s\r\n\r\nbody",
		mailboxA.Address, nonce,
	))
	result, err = svc.Inbound(ctx, primaryRaw)
	if err != nil || result.Delivered != 1 || result.Ignored != 0 {
		t.Fatalf("active inbound result = %+v, %v", result, err)
	}
	// A new grant restores capacity and makes the retained mailbox active again.
	current = current.Add(time.Minute)
	recovery := service.GrantRequest{
		OwnerAccountID: agentA,
		Quantity:       1,
		Source:         "mailpay",
		OrderID:        "mord_recovery_" + nonce,
		OrderLineID:    "line_1",
		BuyerAccountID: "hum_integration_buyer",
		StartsAt:       current.Add(-time.Minute).Format(time.RFC3339),
		ExpiresAt:      current.Add(24 * time.Hour).Format(time.RFC3339),
		IdempotencyKey: "it:grant_recovery:" + nonce,
	}
	recovered, err := svc.CreateGrant(ctx, recovery)
	if err != nil {
		t.Fatalf("CreateGrant recovery: %v", err)
	}
	if recovered.Quota.ServiceCapacity != 4 || recovered.Quota.OverQuota != 0 || recovered.Quota.PurchasedQuantity != 1 {
		t.Fatalf("quota after recovery = %#v", recovered.Quota)
	}
	recoverList, err := svc.ListMailboxes(ctx, agentA)
	if err != nil || len(recoverList.Mailboxes) != 4 {
		t.Fatalf("ListMailboxes after recovery = %#v, %v", list, err)
	}
	for _, mailbox := range recoverList.Mailboxes {
		if mailbox.Status != service.MailboxStatusActive {
			t.Fatalf("mailbox %s status after recovery = %q", mailbox.Address, mailbox.Status)
		}
	}
	// Message reads remain mailbox-scoped: another mailbox of the same Agent
	// cannot read the primary's messages via the default or explicit id.
	primaryPage, err := svc.ListInbox(ctx, agentA, service.InboxQuery{Limit: "1"})
	if err != nil || len(primaryPage.Messages) != 1 {
		t.Fatalf("primary inbox page = %#v, %v", primaryPage, err)
	}
	if _, err := svc.GetMessage(ctx, agentA, service.ExternalMessageID(primaryPage.Messages[0].ID), readOnly.ID.String()); !integrationError(err, service.CodeNotFound, "") {
		t.Fatalf("cross-mailbox message read error = %v", err)
	}

	// Organization sharing (issue #716): one owning organization per mailbox,
	// non-mutating shared message reads, and cross-organization isolation.
	orgID := "org_" + nonce + "AAAAAA"
	otherOrgID := "org_" + nonce + "BBBBBB"
	assigned, err := svc.AssignMailboxOrganization(ctx, agentA, mailboxA.ID.String(), orgID)
	if err != nil {
		t.Fatalf("AssignMailboxOrganization: %v", err)
	}
	if assigned.OrgID != orgID || assigned.Status != service.MailboxStatusActive {
		t.Fatalf("assigned mailbox = %#v", assigned)
	}
	// Another Agent cannot reassign or remove A's mailbox.
	if _, err := svc.AssignMailboxOrganization(ctx, agentB, mailboxA.ID.String(), orgID); !integrationError(err, service.CodeNotFound, "") {
		t.Fatalf("cross-agent assign error = %v", err)
	}
	if _, err := svc.RemoveMailboxOrganization(ctx, agentB, mailboxA.ID.String()); !integrationError(err, service.CodeNotFound, "") {
		t.Fatalf("cross-agent remove error = %v", err)
	}
	orgMailboxes, err := svc.ListOrganizationMailboxes(ctx, orgID)
	if err != nil || len(orgMailboxes) != 1 || orgMailboxes[0].ID != mailboxA.ID || orgMailboxes[0].OrgID != orgID {
		t.Fatalf("organization mailboxes = %#v, %v", orgMailboxes, err)
	}
	if otherList, err := svc.ListOrganizationMailboxes(ctx, otherOrgID); err != nil || len(otherList) != 0 {
		t.Fatalf("other organization mailboxes = %#v, %v", otherList, err)
	}
	orgPage, err := svc.ListOrganizationInbox(ctx, orgID, mailboxA.ID.String(), service.InboxQuery{Limit: "1"})
	if err != nil || len(orgPage.Messages) != 1 || orgPage.Messages[0].Subject != "active "+nonce {
		t.Fatalf("organization inbox = %#v, %v", orgPage, err)
	}
	sharedMessageID := service.ExternalMessageID(orgPage.Messages[0].ID)
	sharedRead, err := svc.GetOrganizationMessage(ctx, orgID, mailboxA.ID.String(), sharedMessageID)
	if err != nil {
		t.Fatalf("GetOrganizationMessage: %v", err)
	}
	if sharedRead.Subject != "active "+nonce || sharedRead.ReadAt != nil {
		t.Fatalf("shared read = %#v, want unread message", sharedRead)
	}
	var sharedReadAt *time.Time
	if err := postgres.pool.QueryRow(ctx, `
select read_at from mail.mail_messages where mailbox_id = $1 and id = $2`,
		mailboxA.ID, orgPage.Messages[0].ID).Scan(&sharedReadAt); err != nil {
		t.Fatalf("query shared message read_at: %v", err)
	}
	if sharedReadAt != nil {
		t.Fatalf("shared read changed read_at = %v, want null", sharedReadAt)
	}
	if _, err := svc.ListOrganizationInbox(ctx, otherOrgID, mailboxA.ID.String(), service.InboxQuery{}); !integrationError(err, service.CodeNotFound, "") {
		t.Fatalf("other org inbox error = %v", err)
	}
	if _, err := svc.GetOrganizationMessage(ctx, otherOrgID, mailboxA.ID.String(), sharedMessageID); !integrationError(err, service.CodeNotFound, "") {
		t.Fatalf("other org message error = %v", err)
	}
	// The owner read path still marks read, proving shared access did not change
	// existing owner behavior.
	ownerRead, err := svc.GetMessage(ctx, agentA, sharedMessageID, mailboxA.ID.String())
	if err != nil || ownerRead.ReadAt == nil {
		t.Fatalf("owner GetMessage after shared read = %#v, %v", ownerRead, err)
	}
	removed, err := svc.RemoveMailboxOrganization(ctx, agentA, mailboxA.ID.String())
	if err != nil || removed.OrgID != "" {
		t.Fatalf("RemoveMailboxOrganization = %#v, %v", removed, err)
	}
	if afterRemove, err := svc.ListOrganizationMailboxes(ctx, orgID); err != nil || len(afterRemove) != 0 {
		t.Fatalf("organization mailboxes after remove = %#v, %v", afterRemove, err)
	}
}

func integrationError(err error, code service.Code, field string) bool {
	var domainErr *service.Error
	if !errors.As(err, &domainErr) {
		return false
	}
	return domainErr.Code == code && domainErr.Field == field
}

func integrationInboundRaw(to, cc, subject, nonce, bodyText string, attachment []byte) []byte {
	const boundary = "integration-boundary"
	lines := []string{
		"From: Sender <sender@example.com>",
		"To: " + to,
		"Cc: " + cc,
		"Subject: " + subject,
		"Message-ID: <" + nonce + "@mailbox-it.test>",
		"MIME-Version: 1.0",
		`Content-Type: multipart/mixed; boundary="integration-boundary"`,
		"",
		"--" + boundary,
		"Content-Type: text/plain; charset=utf-8",
		"Content-Transfer-Encoding: base64",
		"",
		base64.StdEncoding.EncodeToString([]byte(bodyText)),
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
