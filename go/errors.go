package storemcp

import (
	"errors"
	"fmt"
	"strings"
)

// SkinError is an MCP protocol-surface error with stable machine codes.
type SkinError struct {
	Code       string `json:"code"`
	Message    string `json:"message"`
	DetailCode string `json:"detailCode,omitempty"`
	LegacyCode string `json:"legacyCode,omitempty"`
	Cause      error  `json:"-"`
	EventType  string `json:"-"`
	HostCode   string `json:"-"`
	HostName   string `json:"-"`
}

func (e *SkinError) Error() string { return e.Message }
func (e *SkinError) Unwrap() error { return e.Cause }

// ErrorOf normalizes skin, host and core errors in spec/03 order.
func ErrorOf(err error) *SkinError {
	if err == nil {
		return nil
	}
	var skin *SkinError
	if errors.As(err, &skin) {
		return skin
	}
	code, name, eventType := "", "", ""
	var coder interface{ ErrorCode() string }
	if errors.As(err, &coder) {
		code = coder.ErrorCode()
	}
	var namer interface{ ErrorName() string }
	if errors.As(err, &namer) {
		name = namer.ErrorName()
	}
	var eventTyped interface{ EventType() string }
	if errors.As(err, &eventTyped) {
		eventType = eventTyped.EventType()
	}
	if coded, ok := err.(interface{ Code() string }); ok && code == "" {
		code = coded.Code()
	}
	if eventType == "profile_blocked" || code == "profile_blocked" {
		return &SkinError{Code: "planError", DetailCode: "profileBlocked", Message: err.Error()}
	}
	switch name {
	case "AskExhausted":
		return &SkinError{Code: "askExhausted", Message: err.Error(), Cause: err}
	case "PermissionError":
		return &SkinError{Code: "permissionDenied", Message: err.Error(), Cause: err}
	case "NoContextError":
		return &SkinError{Code: "noContext", Message: err.Error(), Cause: err}
	case "ProfileViolation":
		return &SkinError{Code: "profileBlocked", Message: err.Error(), Cause: err}
	}
	if code == "no_context" {
		return &SkinError{Code: "noContext", Message: err.Error(), Cause: err}
	}
	msg := err.Error()
	switch {
	case strings.HasPrefix(msg, "ERR_PERMISSION:"):
		return &SkinError{Code: "planError", DetailCode: "permissionDenied", Message: msg, Cause: err}
	case strings.HasPrefix(msg, "ERR_NO_CONTEXT:"):
		return &SkinError{Code: "planError", DetailCode: "noContext", Message: msg, Cause: err}
	case strings.HasPrefix(msg, "ERR_NOT_FOUND:"), strings.HasPrefix(msg, "ERR_RESOURCE_NOT_FOUND:"):
		return &SkinError{Code: "planError", DetailCode: "not_found", Message: msg, Cause: err}
	case code == "NOT_FOUND" || code == "ERR_NOT_FOUND":
		return &SkinError{Code: "planError", DetailCode: "not_found", Message: msg, Cause: err}
	default:
		return &SkinError{Code: "planError", Message: msg, Cause: err}
	}
}

// ContextErrorOf separates permission failures from identity provider failures.
func ContextErrorOf(err error) *SkinError {
	if err == nil {
		return nil
	}
	// Node context mapping special-cases only PermissionError. no_context from
	// a provider is still an identity-construction failure (unauthenticated).
	normalized := ErrorOf(err)
	if normalized.Code == "permissionDenied" || normalized.DetailCode == "permissionDenied" {
		return normalized
	}
	return &SkinError{Code: "planError", DetailCode: "unauthenticated", Message: err.Error(), Cause: err}
}

// AssertObject rejects missing, null, array and scalar body/set arguments.
func AssertObject(value any, field string) (map[string]any, error) {
	object, ok := value.(map[string]any)
	if !ok {
		return nil, &SkinError{Code: "invalidBody", Message: fmt.Sprintf("%s 必须为 JSON 对象（数组/标量拒绝，spec/02）", field)}
	}
	return object, nil
}

func invalidParam(format string, args ...any) error {
	return &SkinError{Code: "invalidParam", Message: fmt.Sprintf(format, args...)}
}

func asString(args map[string]any, key string) string {
	value, _ := args[key].(string)
	return value
}

func asParams(value any) (map[string]any, error) {
	if value == nil {
		return nil, nil
	}
	object, ok := value.(map[string]any)
	if !ok {
		return nil, invalidParam("params 必须为 JSON 对象")
	}
	return object, nil
}
