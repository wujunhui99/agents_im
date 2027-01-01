package scope

import (
	"testing"

	"github.com/wujunhui99/agents_im/pkg/apperror"
)

func TestRegistryMatchesDesign(t *testing.T) {
	for _, want := range []string{
		"mcp:message.read", "mcp:message.write", "mcp:group.read", "mcp:group.write",
		"mcp:contact.read", "mcp:contact.write", "mcp:media.write", "mcp:presence",
		"mcp:agent.invoke", "mcp:agent.manage", "mcp:mail.read", "mcp:mail.write",
	} {
		if !Registered(want) {
			t.Fatalf("scope %q must be registered", want)
		}
	}
	if Registered("mcp:message.reed") {
		t.Fatal("typo scope must not be registered")
	}
}

func TestParseDropsUnknownAndDuplicatesInOrder(t *testing.T) {
	got := Parse("mcp:message.write  mcp:message.read mcp:message.write mcp:nope")
	if len(got) != 2 || got[0] != MessageWrite || got[1] != MessageRead {
		t.Fatalf("Parse = %v", got)
	}
}

func TestContainsAndIsSubset(t *testing.T) {
	granted := "mcp:message.read mcp:message.write"
	if !Contains(granted, "mcp:message.write") {
		t.Fatal("expected scope present")
	}
	if Contains(granted, "mcp:group.read") {
		t.Fatal("unexpected scope present")
	}
	if !IsSubset("mcp:message.read", granted) {
		t.Fatal("expected requested subset of granted")
	}
	if IsSubset("mcp:group.read", granted) {
		t.Fatal("unexpected requested outside granted")
	}
}

func TestIntersectNarrowsAndDefaultsToAllowed(t *testing.T) {
	allowed := "mcp:message.read mcp:message.write mcp:group.read"
	got := Intersect("mcp:message.write mcp:message.read", allowed)
	if String(got) != "mcp:message.write mcp:message.read" {
		t.Fatalf("Intersect = %v", got)
	}
	if String(Intersect("", allowed)) != "mcp:message.read mcp:message.write mcp:group.read" {
		t.Fatalf("empty request must keep every allowed scope: %v", Intersect("", allowed))
	}
}

func TestNormalizeRequestedRejectsUnknownAndDefaults(t *testing.T) {
	raw, err := NormalizeRequested(nil, DefaultAgentScopes)
	if err != nil {
		t.Fatalf("normalize defaults: %v", err)
	}
	if !Contains(raw, MessageWrite) {
		t.Fatalf("defaults missing write scope: %q", raw)
	}
	if !Contains(raw, AgentManage) {
		t.Fatalf("defaults missing agent profile management scope: %q", raw)
	}
	if _, err := NormalizeRequested([]string{"mcp:message.write", "mcp:wat"}, DefaultAgentScopes); err == nil {
		t.Fatal("unknown scope must be rejected")
	} else if appErr := apperror.From(err); appErr.Code != apperror.CodeInvalidArgument {
		t.Fatalf("error code = %v, want invalid argument", appErr.Code)
	}
	if _, err := NormalizeRequested([]string{"mcp:message.write", " mcp:message.write "}, nil); err != nil {
		t.Fatalf("duplicates must be de-duplicated: %v", err)
	}
}

func TestIsMailOnlyAndFilterMailOnly(t *testing.T) {
	if IsMailOnly("") || IsMailOnly("   ") {
		t.Fatal("empty scope must not be mail-only")
	}
	if !IsMailOnly("mcp:mail.read") || !IsMailOnly("mcp:mail.read mcp:mail.write") {
		t.Fatal("mail scopes must be recognized as mail-only")
	}
	for _, raw := range []string{
		"mcp:mail.read mcp:message.read",
		"mcp:message.read",
		"mcp:mail.read mcp:nope",
	} {
		if IsMailOnly(raw) {
			t.Fatalf("%q must not be mail-only", raw)
		}
	}

	got := FilterMailOnly("mcp:mail.write mcp:message.read mcp:mail.read mcp:mail.write mcp:nope")
	if String(got) != "mcp:mail.write mcp:mail.read" {
		t.Fatalf("FilterMailOnly = %v", got)
	}
	if len(FilterMailOnly("mcp:message.read mcp:group.read")) != 0 {
		t.Fatal("non-mail scopes must filter to an empty set")
	}
	if len(MailScopes) != 2 || MailScopes[0] != MailRead || MailScopes[1] != MailWrite {
		t.Fatalf("MailScopes = %v", MailScopes)
	}
}
