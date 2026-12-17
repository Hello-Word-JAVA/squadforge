package result

import (
	"encoding/json"
	"net/http"

	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/i18n"
)

// Envelope matches upstream Java `com.aliyun.autowonder.common.result.Result<T>` wire JSON 100%:
// - `Result.ok(data)` emits `success: true`, `code: "0"`, `message: ""`, `data`, `traceId`, `request_id`.
type Envelope[T any] struct {
	Success   bool   `json:"success"`
	Code      string `json:"code"`
	Message   string `json:"message"`
	Data      T      `json:"data"`
	TraceID   string `json:"traceId,omitempty"`
	RequestID string `json:"request_id,omitempty"`
}

// PageResult matches upstream Java `com.aliyun.autowonder.common.result.PageResult<T>` wire JSON 100%:
// fields are `list`, `total`, `pageNum`, `pageSize`.
type PageResult[T any] struct {
	List     []T   `json:"list"`
	Total    int64 `json:"total"`
	PageNum  int   `json:"pageNum"`
	PageSize int   `json:"pageSize"`
}

func NewPage[T any](list []T, total int64, pageNum, pageSize int) PageResult[T] {
	if list == nil {
		list = make([]T, 0)
	}
	return PageResult[T]{
		List:     list,
		Total:    total,
		PageNum:  pageNum,
		PageSize: pageSize,
	}
}

type ErrorDef struct {
	Code       string
	MessageKey string
	DefaultZh  string
}

type BizError struct {
	Code       string
	MessageKey string
	Args       []any
	Diagnostic string
	HTTPStatus int
	Data       any
	Cause      error
}

func (e *BizError) Error() string {
	if e.Diagnostic != "" {
		return e.Diagnostic
	}
	return e.Code + ":" + e.MessageKey
}

func (e *BizError) Unwrap() error {
	return e.Cause
}

func DefaultHTTPStatusForCode(code string) int {
	switch code {
	case "10401", "51017":
		return http.StatusUnauthorized
	case "10403", "11001", "12008", "51015":
		return http.StatusForbidden
	case "10001", "12007":
		return http.StatusBadRequest
	case "10409", "13024", "12009", "12010", "12011":
		return http.StatusConflict
	case "10429":
		return http.StatusTooManyRequests
	default:
		return http.StatusOK
	}
}

func FromErrorDef(def ErrorDef, httpStatus int) *BizError {
	if httpStatus <= 0 {
		httpStatus = DefaultHTTPStatusForCode(def.Code)
	}
	return &BizError{
		Code:       def.Code,
		MessageKey: def.MessageKey,
		Diagnostic: def.DefaultZh,
		HTTPStatus: httpStatus,
	}
}

func NewKeyedError(code, key string, args []any, diagnostic string, httpStatus int, cause error) *BizError {
	copied := make([]any, len(args))
	copy(copied, args)
	if httpStatus <= 0 {
		httpStatus = http.StatusOK
	}
	return &BizError{
		Code:       code,
		MessageKey: key,
		Args:       copied,
		Diagnostic: diagnostic,
		HTTPStatus: httpStatus,
		Cause:      cause,
	}
}

func OK[T any](data T) Envelope[T] {
	return Envelope[T]{
		Success: true,
		Code:    "0",
		Message: "",
		Data:    data,
	}
}

func Fail[T any](err *BizError, loc i18n.Locale) Envelope[T] {
	var zero T
	msg := err.Diagnostic
	if err.MessageKey != "" {
		msg = i18n.Render(err.MessageKey, err.Args, err.Diagnostic, loc)
	}
	return Envelope[T]{
		Success: false,
		Code:    err.Code,
		Message: msg,
		Data:    zero,
	}
}

func WriteJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json;charset=UTF-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func WriteOK[T any](w http.ResponseWriter, data T) {
	WriteJSON(w, http.StatusOK, OK(data))
}

func WriteError(w http.ResponseWriter, r *http.Request, err *BizError) {
	loc := i18n.LocaleZhCN
	if r != nil {
		loc = i18n.ParseAcceptLanguage(r.Header.Get("Accept-Language"))
	}
	status := err.HTTPStatus
	if status <= 0 {
		status = http.StatusOK
	}
	env := Envelope[any]{
		Success: false,
		Code:    err.Code,
		Message: err.Diagnostic,
		Data:    err.Data,
	}
	if err.MessageKey != "" {
		env.Message = i18n.Render(err.MessageKey, err.Args, err.Diagnostic, loc)
	}
	WriteJSON(w, status, env)
}
