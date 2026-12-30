package gateway

const mailboxIDDescription = "optional mailbox id returned by list_mailboxes; omit to use this agent's primary mailbox"

func claimMailboxSchema() map[string]any {
	return objectSchema(map[string]any{
		"prefix": stringProperty("desired mailbox prefix: 3-32 lowercase letters, digits, dots, underscores or hyphens; must start/end with a letter or digit, and must not be a reserved name. The final address is <prefix>@<domain>."),
		"domain": stringProperty("optional mailbox domain suffix returned by list_mailbox_domains; omit to let the mailbox service choose its default domain"),
	}, "prefix")
}

func getMailboxSchema() map[string]any {
	return objectSchema(map[string]any{
		"mailbox_id": stringProperty(mailboxIDDescription),
	})
}

func listInboxSchema() map[string]any {
	return objectSchema(map[string]any{
		"mailbox_id":  stringProperty(mailboxIDDescription),
		"limit":       integerProperty("maximum number of messages to return (default 20, 1-50)", 1, 50, 20, true),
		"cursor":      stringProperty("opaque pagination cursor returned as next_cursor by the previous call"),
		"unread_only": map[string]any{"type": "boolean", "description": "when true, return only unread messages", "default": false},
	})
}

func readEmailSchema() map[string]any {
	return objectSchema(map[string]any{
		"message_id": stringProperty("message id from list_inbox (msg_...)"),
		"mailbox_id": stringProperty(mailboxIDDescription),
	}, "message_id")
}
