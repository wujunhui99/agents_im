package gateway

// Hand-written JSON schemas for the user-capability parity tools (issue #715).
// Like the other schemas they document the exact contract and the handler
// validates every argument again with a stable INVALID_ARGUMENT error.

func getMyProfileSchema() map[string]any { return emptySchema() }

func updateMyProfileSchema() map[string]any {
	return objectSchema(map[string]any{
		"display_name": stringProperty("new display name (1-64 characters); when only one of display_name/name is provided the other mirrors it"),
		"name":         stringProperty("new name (1-64 characters); mirrors display_name when that is omitted"),
		"gender":       enumProperty("profile gender", "unknown", "male", "female", "other"),
		"birth_date":   stringProperty("birth date string (YYYY-MM-DD); empty string clears it"),
		"region":       stringProperty("region string (up to 128 characters); empty string clears it"),
	})
}

func updateMyAvatarSchema() map[string]any {
	return objectSchema(map[string]any{
		"media_id": stringProperty("med_ public id of an already uploaded ready avatar-purpose media object owned by this agent (purpose=avatar)"),
	}, "media_id")
}

func getUserProfileSchema() map[string]any {
	return objectSchema(map[string]any{
		"user_id": stringProperty(accountIDDescription + "account whose public profile to read"),
	}, "user_id")
}

func getUserByEmailSchema() map[string]any {
	return objectSchema(map[string]any{
		"email": stringProperty("exact account email to look up (case-insensitive)"),
	}, "email")
}

func getFriendshipSchema() map[string]any {
	return objectSchema(map[string]any{
		"user_id": stringProperty(accountIDDescription + "the other party of the friendship"),
	}, "user_id")
}

func deleteFriendSchema() map[string]any {
	return objectSchema(map[string]any{
		"user_id": stringProperty(accountIDDescription + "accepted friend to remove"),
	}, "user_id")
}

func createGroupSchema() map[string]any {
	return objectSchema(map[string]any{
		"name":        stringProperty("group display name (1-64 characters)"),
		"description": stringProperty("optional group description/announcement (up to 256 characters)"),
		"member_user_ids": map[string]any{
			"type":        "array",
			"description": "optional hum_/agt_ members to add at creation (the creator is always added as owner)",
			"items":       map[string]any{"type": "string"},
		},
	}, "name")
}

func getGroupSchema() map[string]any {
	return objectSchema(map[string]any{
		"group_id": stringProperty("public group id: grp_ followed by 22 base62 characters"),
	}, "group_id")
}

func updateGroupSchema() map[string]any {
	return objectSchema(map[string]any{
		"group_id":     stringProperty("public group id: grp_ followed by 22 base62 characters"),
		"name":         stringProperty("new group name (1-64 characters); omit to keep the current name"),
		"description":  stringProperty("new group description/announcement (up to 256 characters); when announcement is also set, announcement wins"),
		"announcement": stringProperty("new group announcement (stored as the group description); omit to keep the current value"),
	}, "group_id")
}

func addGroupMemberSchema() map[string]any {
	return objectSchema(map[string]any{
		"group_id": stringProperty("public group id: grp_ followed by 22 base62 characters"),
		"user_id":  stringProperty(accountIDDescription + "optional member to add; only the group owner may add another account. Omit to add/join this agent itself"),
	}, "group_id")
}

func leaveGroupSchema() map[string]any {
	return objectSchema(map[string]any{
		"group_id": stringProperty("public group id: grp_ followed by 22 base62 characters"),
	}, "group_id")
}

func kickGroupMemberSchema() map[string]any {
	return objectSchema(map[string]any{
		"group_id": stringProperty("public group id: grp_ followed by 22 base62 characters"),
		"user_id":  stringProperty(accountIDDescription + "group member to remove (owner/admin only; the owner cannot be kicked)"),
	}, "group_id", "user_id")
}

func createUploadIntentSchema() map[string]any {
	return objectSchema(map[string]any{
		"purpose":      enumProperty("media purpose. avatar = account avatar (jpeg/png/webp, <=5 MiB); message_image = chat image (jpeg/png/webp/gif, <=15 MiB); message_file = chat file (<=20 MiB, allowed document types)", "avatar", "message_image", "message_file"),
		"filename":     stringProperty("original file name (up to 128 characters)"),
		"content_type": stringProperty("MIME type of the file, e.g. image/png or application/pdf; must be allowed for the purpose"),
		"size_bytes":   integerProperty("exact file size in bytes (must be positive and within the purpose limit)", 1, 20*1024*1024, 0, false),
		"sha256":       stringProperty("whole-file SHA-256 as 64 lowercase hex characters; also sent as the base64 x-amz-checksum-sha256 header on the upload PUT"),
		"width":        integerProperty("optional image width in pixels (images only)", 0, 100000, 0, false),
		"height":       integerProperty("optional image height in pixels (images only)", 0, 100000, 0, false),
	}, "purpose", "filename", "content_type", "size_bytes", "sha256")
}

func completeUploadSchema() map[string]any {
	return objectSchema(map[string]any{
		"media_id": stringProperty("med_ public id returned by create_upload_intent after the file was PUT to upload_url"),
	}, "media_id")
}

func getMediaURLSchema() map[string]any {
	return objectSchema(map[string]any{
		"media_id": stringProperty("med_ public id of the media object"),
		"msg_id":   stringProperty("msg_ public id of a message referencing this media; required when downloading media this agent did not upload"),
	}, "media_id")
}
