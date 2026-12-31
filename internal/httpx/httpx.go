package httpx

import (
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/washhome/api/internal/i18n"
)

// Error is an application error carrying an HTTP status and a stable code.
type Error struct {
	Status  int
	Code    string
	Message string
	Err     error
}

func (e *Error) Error() string {
	if e.Err != nil {
		return e.Message + ": " + e.Err.Error()
	}
	return e.Message
}

func (e *Error) Unwrap() error { return e.Err }

func NewError(status int, code, message string) *Error {
	return &Error{Status: status, Code: code, Message: message}
}

func Wrap(err error, status int, code, message string) *Error {
	return &Error{Status: status, Code: code, Message: message, Err: err}
}

func BadRequest(message string) *Error {
	return NewError(http.StatusBadRequest, "bad_request", message)
}

func ValidationError(message string) *Error {
	return NewError(http.StatusUnprocessableEntity, "validation_error", message)
}

func Unauthorized(message string) *Error {
	return NewError(http.StatusUnauthorized, "unauthorized", message)
}

func Forbidden(message string) *Error {
	return NewError(http.StatusForbidden, "forbidden", message)
}

func NotFound(message string) *Error {
	return NewError(http.StatusNotFound, "not_found", message)
}

func Conflict(message string) *Error {
	return NewError(http.StatusConflict, "conflict", message)
}

func Internal(err error) *Error {
	return Wrap(err, http.StatusInternalServerError, "internal_error", "erro interno do servidor")
}

func ServiceUnavailable(message string) *Error {
	return NewError(http.StatusServiceUnavailable, "service_unavailable", message)
}

type ErrorBody struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type ErrorResponse struct {
	Error ErrorBody `json:"error"`
}

// Language is the one the client asked for in Accept-Language.
func Language(c *gin.Context) string { return i18n.Match(c.GetHeader("Accept-Language")) }

// translated is false where an administrator or a sponsor edits the stored
// texts: a translation there would be saved over the original.
func translated(c *gin.Context) bool {
	path := c.FullPath()
	for _, prefix := range []string{"/api/v1/admin/goals", "/api/v1/admin/store", "/api/v1/sponsor"} {
		if strings.HasPrefix(path, prefix) {
			return false
		}
	}
	return true
}

func localize(c *gin.Context, data any) any {
	c.Writer.Header().Add("Vary", "Accept-Language")
	if !translated(c) {
		return data
	}
	return i18n.Data(Language(c), data)
}

// RespondError writes err as a standard error envelope.
func RespondError(c *gin.Context, err error) {
	c.Writer.Header().Add("Vary", "Accept-Language")
	var appErr *Error
	if !errors.As(err, &appErr) {
		slog.Error("unhandled error", "error", err, "path", c.FullPath())
		c.AbortWithStatusJSON(http.StatusInternalServerError, ErrorResponse{
			Error: ErrorBody{Code: "internal_error", Message: i18n.T(Language(c), "erro interno do servidor")},
		})
		return
	}
	if appErr.Status >= 500 {
		slog.Error("request failed", "status", appErr.Status, "code", appErr.Code, "error", appErr.Error(), "path", c.FullPath())
	}
	c.AbortWithStatusJSON(appErr.Status, ErrorResponse{
		Error: ErrorBody{Code: appErr.Code, Message: i18n.T(Language(c), appErr.Message)},
	})
}

func Data(c *gin.Context, status int, data interface{}) {
	c.JSON(status, gin.H{"data": localize(c, data)})
}

func OK(c *gin.Context, data interface{}) {
	Data(c, http.StatusOK, data)
}

func Created(c *gin.Context, data interface{}) {
	Data(c, http.StatusCreated, data)
}

func NoContent(c *gin.Context) {
	c.Status(http.StatusNoContent)
}

type Meta struct {
	Page       int   `json:"page"`
	PageSize   int   `json:"pageSize"`
	Total      int64 `json:"total"`
	TotalPages int   `json:"totalPages"`
}

func Paginated(c *gin.Context, data interface{}, meta Meta) {
	c.JSON(http.StatusOK, gin.H{"data": localize(c, data), "meta": meta})
}

func NewMeta(page, pageSize int, total int64) Meta {
	totalPages := 0
	if pageSize > 0 {
		totalPages = int((total + int64(pageSize) - 1) / int64(pageSize))
	}
	return Meta{Page: page, PageSize: pageSize, Total: total, TotalPages: totalPages}
}

// Pagination reads page/pageSize query params with sane defaults and limits.
func Pagination(c *gin.Context) (page, pageSize int) {
	page = 1
	pageSize = 20
	if raw := c.Query("page"); raw != "" {
		if v, err := strconv.Atoi(raw); err == nil && v > 0 {
			page = v
		}
	}
	if raw := c.Query("pageSize"); raw != "" {
		if v, err := strconv.Atoi(raw); err == nil && v > 0 {
			pageSize = v
		}
	}
	if pageSize > 100 {
		pageSize = 100
	}
	return page, pageSize
}
