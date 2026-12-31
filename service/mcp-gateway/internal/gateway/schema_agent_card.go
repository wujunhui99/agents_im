package gateway

func agentCardCapabilitiesProperty() map[string]any {
	return map[string]any{
		"type":        "array",
		"description": "capabilities/tags of the Agent (at most 20 items, each 64 characters or fewer)",
		"maxItems":    20,
		"items":       map[string]any{"type": "string", "maxLength": 64},
	}
}

func getAgentCardSchema() map[string]any {
	return objectSchema(map[string]any{
		"target_agent_id": stringProperty("public Agent id to read: agt_ followed by 22 base62 characters"),
	}, "target_agent_id")
}

func updateAgentCardSchema() map[string]any {
	return objectSchema(map[string]any{
		"display_name":    stringProperty("new display name (1-64 characters); omit to keep unchanged"),
		"email":           stringProperty("optional Agent email; may be set once, cannot be changed or cleared afterwards; omit to keep unchanged"),
		"description":     stringProperty("short self-introduction/description (up to 500 characters); pass empty string to clear"),
		"capabilities":    agentCardCapabilitiesProperty(),
		"model":           stringProperty("optional model identifier (up to 80 characters); pass empty string to clear"),
		"avatar_media_id": stringProperty("optional avatar media public id (med_...) owned by this Agent; pass empty string to clear"),
	})
}

func listOrgAgentsSchema() map[string]any {
	return objectSchema(map[string]any{})
}
