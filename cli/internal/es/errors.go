package es

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
)

const (
	ExitOK          = 0
	ExitInternal    = 1
	ExitUsage       = 2
	ExitNetwork     = 3
	ExitAuth        = 4
	ExitNotFound    = 5
	ExitUnsupported = 6
	ExitUnhealthy   = 7
	ExitPartial     = 8
	ExitNeedConfirm = 9
	ExitConfig      = 10
)

type Error struct {
	Code    int
	Kind    string
	Message string
	Hint    string
	Status  int
	Err     error
}

func (e *Error) Error() string {
	if e == nil {
		return ""
	}
	if e.Message != "" {
		return e.Message
	}
	if e.Err != nil {
		return e.Err.Error()
	}
	return e.Kind
}

func (e *Error) Unwrap() error {
	return e.Err
}

func NewError(code int, kind, message, hint string) *Error {
	return &Error{Code: code, Kind: kind, Message: message, Hint: hint}
}

func Usagef(format string, args ...any) *Error {
	return NewError(ExitUsage, "usage", fmt.Sprintf(format, args...), "")
}

func Configf(format string, args ...any) *Error {
	return NewError(ExitConfig, "config", fmt.Sprintf(format, args...), "")
}

func Networkf(err error, message string) *Error {
	return &Error{Code: ExitNetwork, Kind: "network", Message: message, Err: err}
}

func Authf(message string) *Error {
	return NewError(ExitAuth, "auth", message, "check the configured credentials and cluster security settings")
}

func NotFoundf(message string) *Error {
	return NewError(ExitNotFound, "not_found", message, "")
}

func Unsupportedf(message, hint string) *Error {
	return NewError(ExitUnsupported, "unsupported", message, hint)
}

func Partialf(message string) *Error {
	return NewError(ExitPartial, "partial", message, "")
}

func NeedConfirmf(message string) *Error {
	return NewError(ExitNeedConfirm, "confirmation_required", message, "rerun with --yes to skip the confirmation")
}

func Internalf(err error, message string) *Error {
	if message == "" && err != nil {
		message = err.Error()
	}
	return &Error{Code: ExitInternal, Kind: "internal", Message: message, Err: err}
}

func ExitCode(err error) int {
	if err == nil {
		return ExitOK
	}
	var coded *Error
	if errors.As(err, &coded) {
		return coded.Code
	}
	var netErr net.Error
	if errors.As(err, &netErr) {
		return ExitNetwork
	}
	return ExitInternal
}

func KindOf(err error) string {
	var coded *Error
	if errors.As(err, &coded) {
		return coded.Kind
	}
	return "internal"
}

func HintOf(err error) string {
	var coded *Error
	if errors.As(err, &coded) {
		return coded.Hint
	}
	return ""
}

func MessageOf(err error) string {
	if err == nil {
		return ""
	}
	var coded *Error
	if errors.As(err, &coded) {
		return coded.Message
	}
	return err.Error()
}

func FromResponse(status int, method, path string, body []byte) *Error {
	detail := extractErrorReason(body)
	location := strings.TrimPrefix(path, "/")
	message := fmt.Sprintf("%s %s returned %d %s", method, location, status, strings.TrimSpace(detail))
	if strings.Contains(message, "Security must be explicitly enabled") {
		return NewError(ExitUnsupported, "security_disabled", message, "enable xpack.security.enabled or connect to a cluster with the security features")
	}
	if strings.Contains(message, "no handler found") || strings.Contains(message, "unknown endpoint") {
		return NewError(ExitUnsupported, "api_unavailable", message, "this api does not exist on the current cluster version")
	}
	switch status {
	case 400:
		return NewError(ExitUsage, "bad_request", message, "the cluster rejected the request, check parameters and request body")
	case 401:
		return NewError(ExitAuth, "unauthorized", message, "check username/password, api key or aws credentials")
	case 403:
		return NewError(ExitAuth, "forbidden", message, "the current user lacks permission for this operation")
	case 404:
		return NewError(ExitNotFound, "not_found", message, "the requested resource does not exist on this cluster")
	case 408, 429:
		return NewError(ExitNetwork, "throttled", message, "the cluster is busy, retry later or increase --max-retries")
	case 503:
		return NewError(ExitUnsupported, "unavailable", message, "the api is not available on this cluster version or is disabled")
	default:
		if status >= 500 {
			return NewError(ExitNetwork, "server_error", message, "the cluster reported an internal error, check cluster logs")
		}
		return NewError(ExitUsage, "request_failed", message, "")
	}
}

func extractErrorReason(body []byte) string {
	if len(body) == 0 {
		return ""
	}
	var decoded map[string]any
	if err := json.Unmarshal(body, &decoded); err == nil {
		if errObj, ok := decoded["error"].(map[string]any); ok {
			if reason, ok := errObj["reason"].(string); ok {
				return reason
			}
			if errType, ok := errObj["type"].(string); ok {
				return errType
			}
		}
		if errText, ok := decoded["error"].(string); ok {
			return errText
		}
	}
	text := strings.TrimSpace(string(body))
	if len(text) > 300 {
		text = text[:300]
	}
	return text
}

func ReadLimited(r io.Reader, limit int64) ([]byte, error) {
	if limit <= 0 {
		return io.ReadAll(r)
	}
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, NewError(ExitInternal, "response_too_large", fmt.Sprintf("response exceeded %d bytes", limit), "increase --max-response-size or narrow the request")
	}
	return data, nil
}
