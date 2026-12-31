package handler

import "strings"

// publicOrInternal prefers the external public_id; legacy rows (pre-migration
// 031) fall back to the internal id so old data stays addressable.
func publicOrInternal(public, internal string) string {
	if value := strings.TrimSpace(public); value != "" {
		return value
	}
	return strings.TrimSpace(internal)
}
