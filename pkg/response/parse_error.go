package response

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/wujunhui99/agents_im/pkg/apperror"
)

// go-zero's httpx.Parse returns untyped errors from core/mapping, core/jsonx,
// strconv and time instead of *apperror.Error. Without classification the
// shared error handler would render malformed JSON, wrong field types and
// missing required fields as HTTP 500 INTERNAL. classifyRequestParseError
// recognizes those request-shaping errors and returns a safe 400
// INVALID_ARGUMENT error; anything unrecognized stays an internal error.
var (
	fieldNotSetPattern              = regexp.MustCompile(`^(?:field )?"([A-Za-z0-9_.\[\]-]+)" is not (?:set|fully set)$`)
	fieldNilPattern                 = regexp.MustCompile(`^field "([A-Za-z0-9_.\[\]-]+)" (?:mustn't be nil|is nil|is empty)$`)
	fieldTypeMismatchPattern        = regexp.MustCompile(`^type mismatch for field "([A-Za-z0-9_.\[\]-]+)"`)
	fieldNotDefinedInOptionsPattern = regexp.MustCompile(`for field "([A-Za-z0-9_.\[\]-]+)" is not defined in options`)
)

func classifyRequestParseError(err error) *apperror.Error {
	if err == nil {
		return nil
	}

	var numErr *strconv.NumError
	if errors.As(err, &numErr) {
		return apperror.InvalidArgument("invalid request: invalid parameter value")
	}
	var timeErr *time.ParseError
	if errors.As(err, &timeErr) {
		return apperror.InvalidArgument("invalid request: invalid time value")
	}
	var syntaxErr *json.SyntaxError
	if errors.As(err, &syntaxErr) {
		return apperror.InvalidArgument("invalid request: malformed JSON body")
	}
	var typeErr *json.UnmarshalTypeError
	if errors.As(err, &typeErr) {
		return apperror.InvalidArgument("invalid request: request field has an invalid type")
	}
	var maxBytesErr *http.MaxBytesError
	if errors.As(err, &maxBytesErr) {
		return apperror.InvalidArgument("invalid request: request body is too large")
	}
	if isJSONXError(err) && (errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF)) {
		return apperror.InvalidArgument("invalid request: malformed JSON body")
	}

	msg := err.Error()
	if field := firstMatch(fieldNotSetPattern, msg); field != "" {
		return apperror.InvalidArgument(fmt.Sprintf("invalid request: field %q is required", field))
	}
	if field := firstMatch(fieldTypeMismatchPattern, msg); field != "" {
		return apperror.InvalidArgument(fmt.Sprintf("invalid request: field %q has an invalid type", field))
	}
	if field := firstMatch(fieldNilPattern, msg); field != "" {
		return apperror.InvalidArgument(fmt.Sprintf("invalid request: field %q is invalid", field))
	}
	if field := firstMatch(fieldNotDefinedInOptionsPattern, msg); field != "" {
		return apperror.InvalidArgument(fmt.Sprintf("invalid request: field %q has an invalid value", field))
	}

	switch {
	case msg == "type mismatch", strings.HasPrefix(msg, "type mismatch, "):
		return apperror.InvalidArgument("invalid request: request body has an invalid type")
	case msg == "unsupported type on setting field value":
		return apperror.InvalidArgument("invalid request: request body must be a JSON object")
	case msg == "null element for slice":
		return apperror.InvalidArgument("invalid request: request body contains a null list element")
	case strings.HasPrefix(msg, "the value in map is not string"):
		return apperror.InvalidArgument("invalid request: field has an invalid type")
	case strings.HasPrefix(msg, "expect string for field "):
		return apperror.InvalidArgument("invalid request: field has an invalid type")
	case strings.HasPrefix(msg, "error: value ") && strings.Contains(msg, " is not defined in options "):
		return apperror.InvalidArgument("invalid request: field has an invalid value")
	case strings.HasPrefix(msg, "parsing ") && strings.Contains(msg, "as float32: value out of range"):
		return apperror.InvalidArgument("invalid request: field value is out of range")
	}

	return nil
}

func isJSONXError(err error) bool {
	msg := err.Error()
	return strings.HasPrefix(msg, "string: `") || strings.Contains(msg, "fullName: `")
}

func firstMatch(pattern *regexp.Regexp, value string) string {
	matches := pattern.FindStringSubmatch(value)
	if len(matches) < 2 {
		return ""
	}
	return matches[1]
}
