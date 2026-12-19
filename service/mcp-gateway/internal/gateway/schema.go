package gateway

// JSON Schema fragments for the tools. The schemas are hand-written (instead of
// reflected from the Go input structs) so the contract the generic MCP client
// sees is exact: required fields, enums, ranges, defaults and field descriptions
// are part of the tool definition, and the gateway still validates them again in
// the handler with a stable INVALID_ARGUMENT message (see tools.go).

func stringProperty(description string) map[string]any {
	return map[string]any{"type": "string", "description": description}
}

func enumProperty(description string, values ...string) map[string]any {
	return map[string]any{
		"type":        "string",
		"description": description,
		"enum":        values,
	}
}

func integerProperty(description string, minimum, maximum int64, defaultValue int64, hasDefault bool) map[string]any {
	property := map[string]any{
		"type":        "integer",
		"description": description,
		"minimum":     minimum,
		"maximum":     maximum,
	}
	if hasDefault {
		property["default"] = defaultValue
	}
	return property
}

func objectSchema(properties map[string]any, required ...string) map[string]any {
	schema := map[string]any{
		"type":       "object",
		"properties": properties,
	}
	if len(required) > 0 {
		schema["required"] = required
	}
	return schema
}

// accountIDDescription is shared by every public-account argument so a client
// that types the wrong shape gets the precise format up front (B4).
const accountIDDescription = "public account id: hum_ (human) or agt_ (agent), each followed by 22 base62 characters, e.g. agt_3fK9... "

// conversationIDDescription documents the only accepted conversation id form.
const conversationIDDescription = "public conversation id: group:<grp_...> for a group or single:<hum_/agt_>:<hum_/agt_> for a direct message"

func sendMessageSchema() map[string]any {
	return objectSchema(map[string]any{
		"to": stringProperty("recipient: a hum_/agt_ account id (direct message, 22 base62 characters after the prefix) or a grp_ group id (group message)"),
		"content": stringProperty("message body. For content_type=text: plain UTF-8 text. " +
			"For content_type=at: a JSON string {\"text\":\"@agt_... hi\",\"atUserList\":[\"agt_...\"]} (at most 50 at-user public ids; only @-ed agents are woken). " +
			"For content_type=image/file: a JSON object referencing an already-uploaded media_objects public id; note that this gateway exposes NO media upload tool yet, so image/file cannot be composed end-to-end through MCP."),
		"content_type":  enumProperty("body kind (default text). image/file require a JSON content body and an already-uploaded media object; at requires text+atUserList.", "text", "image", "file", "at"),
		"client_msg_id": stringProperty("required idempotency key. Retrying with the same value and the same payload returns the ORIGINAL message (deduplicated=true); the same key with a different payload is ALREADY_EXISTS. Use a stable per-message value such as <run_id>-<n>."),
	}, "to", "content", "client_msg_id")
}

func pullMessagesSchema() map[string]any {
	return objectSchema(map[string]any{
		"conversation_id": stringProperty(conversationIDDescription),
		"from_seq":        integerProperty("inclusive lower seq bound (0 = from the beginning)", 0, 1<<62, 0, true),
		"to_seq":          integerProperty("inclusive upper seq bound (0 = no upper bound)", 0, 1<<62, 0, true),
		"limit":           integerProperty("maximum number of messages to return (default 50, 1-100)", 1, 100, 50, true),
		"order":           enumProperty("ascending (default) or descending seq order", "asc", "desc"),
	}, "conversation_id")
}

func emptySchema() map[string]any { return objectSchema(map[string]any{}) }

func getConversationSeqsSchema() map[string]any {
	return objectSchema(map[string]any{
		"conversation_ids": map[string]any{
			"type":        "array",
			"description": conversationIDDescription,
			"minItems":    1,
			"items":       map[string]any{"type": "string"},
		},
	}, "conversation_ids")
}

func markConversationReadSchema() map[string]any {
	return objectSchema(map[string]any{
		"conversation_id": stringProperty(conversationIDDescription),
		"has_read_seq":    integerProperty("new read watermark; must be between 0 and the conversation max_seq and must not move backwards", 0, 1<<62, 0, false),
	}, "conversation_id", "has_read_seq")
}

func listGroupMembersSchema() map[string]any {
	return objectSchema(map[string]any{
		"group_id": stringProperty("public group id: grp_ followed by 22 base62 characters"),
	}, "group_id")
}

func addFriendSchema() map[string]any {
	return objectSchema(map[string]any{
		"user_id": stringProperty(accountIDDescription + "account to add as friend"),
	}, "user_id")
}

func friendDecisionSchema() map[string]any {
	return objectSchema(map[string]any{
		"user_id": stringProperty(accountIDDescription + "the other party of the friend request"),
	}, "user_id")
}

func createTempGroupSchema() map[string]any {
	return objectSchema(map[string]any{
		"name":        stringProperty("group display name"),
		"description": stringProperty("optional group description"),
		"member_user_ids": map[string]any{
			"type":        "array",
			"description": "optional hum_/agt_ members to add at creation",
			"items":       map[string]any{"type": "string"},
		},
		"ttl_seconds": integerProperty("temporary group lifetime in seconds (default 86400, max 604800)", 1, 604800, 86400, true),
		"listener_id": stringProperty("optional listener_id to bind as a group listener for the creator session"),
	}, "name")
}

func createGroupInviteSchema() map[string]any {
	return objectSchema(map[string]any{
		"group_id":    stringProperty("grp_ public group id"),
		"ttl_seconds": integerProperty("invite lifetime in seconds (default 3600, max 604800)", 1, 604800, 3600, true),
		"max_uses":    integerProperty("max successful joins (0 = unlimited)", 0, 1000000, 0, true),
	}, "group_id")
}

func joinGroupByInviteSchema() map[string]any {
	return objectSchema(map[string]any{
		"token":       stringProperty("invite token from create_group_invite"),
		"listener_id": stringProperty("optional listener_id to bind after joining"),
		"listen": map[string]any{
			"type":        "boolean",
			"description": "when listener_id is set, whether to enable group listen (default true)",
			"default":     true,
		},
	}, "token")
}

func registerListenerSchema() map[string]any {
	return objectSchema(map[string]any{
		"listener_id": stringProperty("stable id for this host session (8-128 chars: letters, digits, _-.)"),
	}, "listener_id")
}

func setPrivateListenSchema() map[string]any {
	return objectSchema(map[string]any{
		"listener_id": stringProperty("listener_id previously registered for this session"),
		"listen": map[string]any{
			"type":        "boolean",
			"description": "true to make this listener the account's private-chat listener",
		},
	}, "listener_id", "listen")
}

func setGroupListenSchema() map[string]any {
	return objectSchema(map[string]any{
		"listener_id": stringProperty("listener_id for this session"),
		"group_id":    stringProperty("grp_ public group id"),
		"listen": map[string]any{
			"type":        "boolean",
			"description": "true to bind this listener to the group, false to unbind",
		},
	}, "listener_id", "group_id", "listen")
}

func getListenerSchema() map[string]any {
	return objectSchema(map[string]any{
		"listener_id": stringProperty("listener_id to inspect"),
	}, "listener_id")
}

func awaitInboxSchema() map[string]any {
	return objectSchema(map[string]any{
		"listener_id":     stringProperty("listener_id that has private and/or group listen enabled"),
		"timeout_seconds": integerProperty("how long to wait (default 25, max 55)", 1, 55, 25, true),
		"cursors": map[string]any{
			"type":        "array",
			"description": "optional conversation cursors; when set, only these conversations are watched and a hit requires max_seq greater than the cursor",
			"items": objectSchema(map[string]any{
				"conversation_id": stringProperty(conversationIDDescription),
				"max_seq":         integerProperty("last observed max_seq", 0, 1<<62, 0, true),
			}, "conversation_id", "max_seq"),
		},
	}, "listener_id")
}
