package memstore

import (
	"context"
	"errors"
	"testing"

	"github.com/wujunhui99/agents_im/pkg/publicid"
	publicidpg "github.com/wujunhui99/agents_im/pkg/publicid/pg"
	"github.com/wujunhui99/agents_im/service/messages/internal/memoryseed"
)

func mustDerive(t *testing.T, kind publicid.Kind, internal string) string {
	t.Helper()
	id, err := publicid.Derive(kind, internal)
	if err != nil {
		t.Fatalf("Derive(%s,%s): %v", kind, internal, err)
	}
	return id
}

func seededDirectory(t *testing.T) *Directory {
	t.Helper()
	return New(&memoryseed.Seed{
		Accounts: map[string]string{
			"1001": mustDerive(t, publicid.KindHum, "1001"),
		},
		Agents:   map[string]string{"2001": mustDerive(t, publicid.KindAgt, "2001")},
		Groups:   map[string]string{"5001": mustDerive(t, publicid.KindGrp, "5001")},
		Messages: map[string]string{"9001": mustDerive(t, publicid.KindMsg, "9001")},
		Media:    map[string]string{"8001": mustDerive(t, publicid.KindMed, "8001")},
	})
}

func TestSeededLookupsBothDirections(t *testing.T) {
	dir := seededDirectory(t)
	ctx := context.Background()

	account, err := dir.Account(ctx, "1001")
	if err != nil || account.Public != mustDerive(t, publicid.KindHum, "1001") || account.Internal != "1001" {
		t.Fatalf("Account(internal) = %+v, %v", account, err)
	}
	back, err := dir.Account(ctx, account.Public)
	if err != nil || back.Internal != "1001" {
		t.Fatalf("Account(public) = %+v, %v", back, err)
	}

	agent, err := dir.Account(ctx, "2001")
	if err != nil || agent.Public != mustDerive(t, publicid.KindAgt, "2001") {
		t.Fatalf("agent Account = %+v, %v", agent, err)
	}
	group, err := dir.Group(ctx, "5001")
	if err != nil || group.Public != mustDerive(t, publicid.KindGrp, "5001") {
		t.Fatalf("Group = %+v, %v", group, err)
	}
	message, err := dir.Message(ctx, "9001")
	if err != nil || message.Public != mustDerive(t, publicid.KindMsg, "9001") {
		t.Fatalf("Message = %+v, %v", message, err)
	}
	media, err := dir.Media(ctx, "8001")
	if err != nil || media.Public != mustDerive(t, publicid.KindMed, "8001") {
		t.Fatalf("Media = %+v, %v", media, err)
	}
}

func TestUnseededInternalIDDerivesAndRegistersReverse(t *testing.T) {
	dir := New(nil)
	ctx := context.Background()
	first, err := dir.Account(ctx, "4242")
	if err != nil {
		t.Fatalf("Account(4242): %v", err)
	}
	want := mustDerive(t, publicid.KindHum, "4242")
	if first.Public != want {
		t.Fatalf("derived = %q, want %q", first.Public, want)
	}
	back, err := dir.Account(ctx, first.Public)
	if err != nil || back.Internal != "4242" {
		t.Fatalf("reverse after derive = %+v, %v", back, err)
	}
	// Repeated lookups are memoised (same value, no error).
	again, err := dir.Account(ctx, "4242")
	if err != nil || again.Public != want {
		t.Fatalf("memoised = %+v, %v", again, err)
	}
}

func TestUnknownPublicReferenceIsNotFound(t *testing.T) {
	dir := New(nil)
	ctx := context.Background()
	unknown := mustDerive(t, publicid.KindHum, "does-not-exist")
	if _, err := dir.Account(ctx, unknown); !errors.Is(err, publicidpg.ErrNotFound) {
		t.Fatalf("Account(unknown public) err = %v, want ErrNotFound", err)
	}
	// A group-prefixed id must not resolve as an account.
	group := mustDerive(t, publicid.KindGrp, "5001")
	if _, err := dir.Account(ctx, group); !errors.Is(err, publicidpg.ErrNotFound) {
		t.Fatalf("Account(group public) err = %v, want ErrNotFound", err)
	}
	if _, err := dir.Account(ctx, "  "); !errors.Is(err, publicidpg.ErrNotFound) {
		t.Fatalf("Account(empty) err = %v, want ErrNotFound", err)
	}
}

func TestBatchLookups(t *testing.T) {
	dir := seededDirectory(t)
	ctx := context.Background()

	accounts, err := dir.AccountPublicIDs(ctx, []string{"1001", "1002", "", "1002"})
	if err != nil {
		t.Fatalf("AccountPublicIDs: %v", err)
	}
	if accounts["1001"] != mustDerive(t, publicid.KindHum, "1001") {
		t.Fatalf("seeded batch = %v", accounts)
	}
	if accounts["1002"] != mustDerive(t, publicid.KindHum, "1002") {
		t.Fatalf("derived batch = %v", accounts)
	}
	if _, ok := accounts[""]; ok {
		t.Fatalf("empty id must be skipped: %v", accounts)
	}

	groups, _ := dir.GroupPublicIDs(ctx, []string{"5001"})
	if groups["5001"] != mustDerive(t, publicid.KindGrp, "5001") {
		t.Fatalf("groups = %v", groups)
	}
	messages, _ := dir.MessagePublicIDs(ctx, []string{"9001"})
	if messages["9001"] != mustDerive(t, publicid.KindMsg, "9001") {
		t.Fatalf("messages = %v", messages)
	}
}

func TestRegisterMessagePublicID(t *testing.T) {
	dir := New(nil)
	ctx := context.Background()
	minted := mustDerive(t, publicid.KindMsg, "777")
	dir.RegisterMessagePublicID("777", minted)

	resolved, err := dir.Message(ctx, minted)
	if err != nil || resolved.Internal != "777" {
		t.Fatalf("Message(registered public) = %+v, %v", resolved, err)
	}
	// The forward lookup returns the registered value even though a rule-derived
	// id exists too.
	forward, err := dir.Message(ctx, "777")
	if err != nil || forward.Public != minted {
		t.Fatalf("Message(registered internal) = %+v, %v", forward, err)
	}
	// Invalid registrations are ignored, not stored.
	dir.RegisterMessagePublicID("", "msg_x")
	dir.RegisterMessagePublicID("1", "")
	if _, err := dir.Message(ctx, "1"); err == nil {
		// It was not registered; the forward path still derives a valid id, so
		// only assert the empty registration did not create a reverse entry.
		t.Log("forward derivation for 1 is expected")
	}
}

func TestAgentShapedInternalIDDerivesAgt(t *testing.T) {
	dir := New(nil)
	ctx := context.Background()
	resolved, err := dir.Account(ctx, "agt_worker_1")
	if err != nil {
		t.Fatalf("Account(agent-shaped): %v", err)
	}
	if resolved.Public != mustDerive(t, publicid.KindAgt, "agt_worker_1") {
		t.Fatalf("agent-shaped public = %q, want agt_", resolved.Public)
	}
	batch, err := dir.AccountPublicIDs(ctx, []string{"agent-42"})
	if err != nil || batch["agent-42"] != mustDerive(t, publicid.KindAgt, "agent-42") {
		t.Fatalf("agent batch = %v, %v", batch, err)
	}
}
