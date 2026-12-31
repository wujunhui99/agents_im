package main

import (
	"testing"
)

// TestSubscriptionHandlersRegistered pins the handler names that the deploy
// route table contract depends on.
func TestSubscriptionHandlersRegistered(t *testing.T) {
	registry, err := buildHandlerRegistry(testContexts(), nil)
	if err != nil {
		t.Fatalf("build handler registry: %v", err)
	}
	for _, name := range []string{
		"subscription.get_plans",
		"subscription.get_subscription",
		"subscription.create_checkout",
		"subscription.upgrade",
		"subscription.cancel",
		"subscription.resume",
		"subscription.portal",
		"subscription.webhook_creem",
	} {
		if _, ok := registry.Lookup(name); !ok {
			t.Fatalf("handler %q is not registered", name)
		}
	}
}
