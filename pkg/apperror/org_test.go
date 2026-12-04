package apperror

import (
	"net/http"
	"testing"
)

func TestOrgMemberLimitReachedIsConflict(t *testing.T) {
	err := OrgMemberLimitReached("organization member limit reached (200)")
	if err.Code != CodeOrgMemberLimitReached {
		t.Fatalf("code = %q, want %q", err.Code, CodeOrgMemberLimitReached)
	}
	if got := HTTPStatus(err); got != http.StatusConflict {
		t.Fatalf("HTTPStatus = %d, want 409", got)
	}
	if got := From(err); got != err {
		t.Fatalf("From should preserve the app error, got %+v", got)
	}
}
