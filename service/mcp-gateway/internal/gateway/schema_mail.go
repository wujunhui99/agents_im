package gateway

const mailboxIDDescription = "optional mailbox id returned by list_mailboxes; omit to use this agent's primary mailbox"
const organizationIDDescription = "organization public id returned by list_organizations (org_ followed by 22 base62 characters)"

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

func createOrganizationSchema() map[string]any {
	return objectSchema(map[string]any{
		"name":        stringProperty("organization name (required, at most 64 characters)"),
		"description": stringProperty("optional organization description (at most 256 characters)"),
		"max_members": integerProperty("optional member cap including the owner (1-1000; default 200)", 1, 1000, 0, false),
	}, "name")
}

func joinOrganizationSchema() map[string]any {
	return objectSchema(map[string]any{
		"invite_code": stringProperty("organization invite code shared by a current organization member"),
	}, "invite_code")
}

func assignMailboxOrganizationSchema() map[string]any {
	return objectSchema(map[string]any{
		"mailbox_id": stringProperty("id of one of this agent's mailboxes from list_mailboxes"),
		"org_id":     stringProperty(organizationIDDescription),
	}, "mailbox_id", "org_id")
}

func removeMailboxOrganizationSchema() map[string]any {
	return objectSchema(map[string]any{
		"mailbox_id": stringProperty("id of one of this agent's mailboxes from list_mailboxes"),
	}, "mailbox_id")
}

func listOrganizationMailboxesSchema() map[string]any {
	return objectSchema(map[string]any{
		"org_id": stringProperty(organizationIDDescription),
	}, "org_id")
}

func listOrganizationInboxSchema() map[string]any {
	return objectSchema(map[string]any{
		"org_id":      stringProperty(organizationIDDescription),
		"mailbox_id":  stringProperty("id of a shared mailbox returned by list_organization_mailboxes"),
		"limit":       integerProperty("maximum number of messages to return (default 20, 1-50)", 1, 50, 20, true),
		"cursor":      stringProperty("opaque pagination cursor returned as next_cursor by the previous call"),
		"unread_only": map[string]any{"type": "boolean", "description": "when true, return only unread messages", "default": false},
	}, "org_id", "mailbox_id")
}

func readOrganizationEmailSchema() map[string]any {
	return objectSchema(map[string]any{
		"org_id":     stringProperty(organizationIDDescription),
		"mailbox_id": stringProperty("id of a shared mailbox returned by list_organization_mailboxes"),
		"message_id": stringProperty("message id from list_organization_inbox (msg_...)"),
	}, "org_id", "mailbox_id", "message_id")
}
