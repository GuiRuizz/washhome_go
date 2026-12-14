package services

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"strings"

	"github.com/washhome/api/internal/httpx"
	"github.com/washhome/api/internal/models"
	"github.com/washhome/api/internal/storage"
	"gorm.io/gorm"
)

const (
	maxPhotoBytes = 5 << 20
	// MediaPrefix starts photo URLs served by this API ("media/avatars/...").
	// Clients resolve them against the API base URL; other photo URLs (such as
	// the Google account picture) are absolute.
	MediaPrefix   = "media/"
	avatarsPrefix = "avatars/"
)

var allowedPhotoTypes = map[string]string{
	"image/jpeg": ".jpg",
	"image/png":  ".png",
	"image/webp": ".webp",
}

// photo is an uploaded image checked by its content, not the client's claim.
type photo struct {
	data        []byte
	contentType string
	ext         string
}

func readPhoto(header *multipart.FileHeader) (*photo, error) {
	if header.Size > maxPhotoBytes {
		return nil, httpx.ValidationError("cada foto pode ter no máximo 5 MB")
	}
	src, err := header.Open()
	if err != nil {
		return nil, httpx.BadRequest("não foi possível ler a foto enviada")
	}
	defer src.Close()
	data, err := io.ReadAll(io.LimitReader(src, maxPhotoBytes+1))
	if err != nil {
		return nil, httpx.BadRequest("não foi possível ler a foto enviada")
	}
	if len(data) > maxPhotoBytes {
		return nil, httpx.ValidationError("cada foto pode ter no máximo 5 MB")
	}
	contentType := http.DetectContentType(data)
	ext, ok := allowedPhotoTypes[contentType]
	if !ok {
		return nil, httpx.ValidationError("as fotos devem ser JPG, PNG ou WebP")
	}
	return &photo{data: data, contentType: contentType, ext: ext}, nil
}

func (p *photo) put(ctx context.Context, store storage.Store, key string) error {
	if err := store.Put(ctx, key, bytes.NewReader(p.data), int64(len(p.data)), p.contentType); err != nil {
		return httpx.Internal(err)
	}
	return nil
}

func randomName() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// MediaService handles profile photos stored in the bucket.
type MediaService struct {
	db    *gorm.DB
	store storage.Store
}

func NewMediaService(db *gorm.DB, store storage.Store) *MediaService {
	return &MediaService{db: db, store: store}
}

// ownAvatarKey returns the storage key of a photo URL this API uploaded for the
// user, or "" for external URLs (Google) and other users' files.
func ownAvatarKey(userID, photoURL string) string {
	key, ok := strings.CutPrefix(photoURL, MediaPrefix)
	if !ok || !strings.HasPrefix(key, avatarsPrefix+userID+"/") {
		return ""
	}
	return key
}

// SetUserPhoto stores a new profile photo and removes the previous upload.
// Each upload gets a new name, so clients can cache photos forever.
func (s *MediaService) SetUserPhoto(ctx context.Context, userID string, header *multipart.FileHeader) error {
	p, err := readPhoto(header)
	if err != nil {
		return err
	}
	var user models.User
	if err := s.db.WithContext(ctx).Select("id", "photo_url").First(&user, "id = ?", userID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return httpx.NotFound("usuário não encontrado")
		}
		return httpx.Internal(err)
	}
	key := avatarsPrefix + userID + "/" + randomName() + p.ext
	if err := p.put(ctx, s.store, key); err != nil {
		return err
	}
	if err := s.db.WithContext(ctx).Model(&models.User{}).Where("id = ?", userID).
		Update("photo_url", MediaPrefix+key).Error; err != nil {
		s.remove(ctx, key)
		return httpx.Internal(err)
	}
	if old := ownAvatarKey(userID, user.PhotoURL); old != "" {
		s.remove(ctx, old)
	}
	return nil
}

// RemoveUserPhoto clears the profile photo and deletes it when uploaded here.
func (s *MediaService) RemoveUserPhoto(ctx context.Context, userID string) error {
	var user models.User
	if err := s.db.WithContext(ctx).Select("id", "photo_url").First(&user, "id = ?", userID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return httpx.NotFound("usuário não encontrado")
		}
		return httpx.Internal(err)
	}
	if err := s.db.WithContext(ctx).Model(&models.User{}).Where("id = ?", userID).
		Update("photo_url", "").Error; err != nil {
		return httpx.Internal(err)
	}
	if old := ownAvatarKey(userID, user.PhotoURL); old != "" {
		s.remove(ctx, old)
	}
	return nil
}

// Avatar opens a public profile photo.
func (s *MediaService) Avatar(ctx context.Context, userID, file string) (*storage.Object, error) {
	obj, err := s.store.Get(ctx, avatarsPrefix+userID+"/"+file)
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			return nil, httpx.NotFound("foto não encontrada")
		}
		return nil, httpx.Internal(err)
	}
	return obj, nil
}

// remove deletes a file the database no longer points to; a failure only
// leaves an orphan behind, so it is logged, not returned.
func (s *MediaService) remove(ctx context.Context, key string) {
	if err := s.store.Delete(ctx, key); err != nil {
		slog.Warn("could not delete stored photo", "key", key, "error", err)
	}
}
