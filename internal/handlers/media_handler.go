package handlers

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/washhome/api/internal/dto"
	"github.com/washhome/api/internal/httpx"
	"github.com/washhome/api/internal/middleware"
	"github.com/washhome/api/internal/storage"
)

const maxPhotoUploadBytes = 6 << 20

// serveObject streams a stored photo to the client.
func serveObject(c *gin.Context, obj *storage.Object, cacheControl string) {
	defer obj.Body.Close()
	contentType := obj.ContentType
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	c.Header("Cache-Control", cacheControl)
	c.Header("X-Content-Type-Options", "nosniff")
	c.DataFromReader(http.StatusOK, obj.Size, contentType, obj.Body, nil)
}

// UploadMyPhoto replaces the signed-in user's profile photo (multipart "photo").
func (h *Handler) UploadMyPhoto(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxPhotoUploadBytes)
	header, err := c.FormFile("photo")
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			httpx.RespondError(c, httpx.ValidationError("a foto pode ter no máximo 5 MB"))
			return
		}
		httpx.RespondError(c, httpx.ValidationError("envie a foto no campo \"photo\""))
		return
	}
	userID := middleware.CurrentUserID(c)
	if err := h.media.SetUserPhoto(c.Request.Context(), userID, header); err != nil {
		httpx.RespondError(c, err)
		return
	}
	h.respondMe(c, userID)
}

// DeleteMyPhoto removes the signed-in user's profile photo.
func (h *Handler) DeleteMyPhoto(c *gin.Context) {
	userID := middleware.CurrentUserID(c)
	if err := h.media.RemoveUserPhoto(c.Request.Context(), userID); err != nil {
		httpx.RespondError(c, err)
		return
	}
	h.respondMe(c, userID)
}

func (h *Handler) respondMe(c *gin.Context, userID string) {
	user, err := h.auth.CurrentUser(c.Request.Context(), userID)
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	httpx.OK(c, dto.FromUser(*user))
}

// Avatar serves a profile photo. Photos are public and never change under the
// same name (a new upload gets a new name), so they can be cached for good.
func (h *Handler) Avatar(c *gin.Context) {
	obj, err := h.media.Avatar(c.Request.Context(), c.Param("user"), c.Param("file"))
	if err != nil {
		httpx.RespondError(c, err)
		return
	}
	serveObject(c, obj, "public, max-age=31536000, immutable")
}
