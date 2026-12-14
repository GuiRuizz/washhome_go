package services

import (
	"context"
	"errors"
	"fmt"
	"mime/multipart"

	"github.com/google/uuid"
	"github.com/washhome/api/internal/httpx"
	"github.com/washhome/api/internal/models"
	"github.com/washhome/api/internal/storage"
	"gorm.io/gorm"
)

// Before/after photos are evidence for complaints: the customer may send
// "before" photos until the wash starts, the assigned Washer "after" photos
// while washing or once completed. They are never edited or deleted.

func servicePhotoKey(orderID, file string) string {
	return "orders/" + orderID + "/" + file
}

// photoStage returns the stage this user may add to the order now.
func photoStage(order models.Order, userID string, role models.Role) (models.PhotoStage, error) {
	switch {
	case role == models.RoleCustomer && order.CustomerID == userID:
		switch order.Status {
		case models.OrderRequested, models.OrderAccepted, models.OrderOnTheWay, models.OrderArrived:
			return models.PhotoBefore, nil
		}
		return "", httpx.Conflict("as fotos de antes só podem ser enviadas até o início da lavagem")
	case role == models.RoleProvider && order.ProviderID != nil && *order.ProviderID == userID:
		if order.Status == models.OrderWashing || order.Status == models.OrderCompleted {
			return models.PhotoAfter, nil
		}
		return "", httpx.Conflict("as fotos de depois só podem ser enviadas durante ou após a lavagem")
	}
	return "", httpx.Forbidden("você não tem acesso a este pedido")
}

// AddPhotos stores the uploaded photos as the stage the user's role allows.
func (s *CompletionService) AddPhotos(ctx context.Context, userID string, role models.Role, orderID string, files []*multipart.FileHeader) ([]models.ServicePhoto, error) {
	var order models.Order
	if err := s.db.WithContext(ctx).First(&order, "id = ?", orderID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, httpx.NotFound("pedido não encontrado")
		}
		return nil, httpx.Internal(err)
	}
	stage, err := photoStage(order, userID, role)
	if err != nil {
		return nil, err
	}
	if len(files) == 0 || len(files) > models.MaxPhotosPerStage {
		return nil, httpx.ValidationError(fmt.Sprintf("envie de 1 a %d fotos", models.MaxPhotosPerStage))
	}

	// Check every photo, then store them, then record them; undo the storage if
	// the record fails.
	photos := make([]models.ServicePhoto, 0, len(files))
	checked := make([]*photo, 0, len(files))
	for _, header := range files {
		p, err := readPhoto(header)
		if err != nil {
			return nil, err
		}
		checked = append(checked, p)
	}
	cleanup := func() {
		for _, p := range photos {
			_ = s.store.Delete(context.WithoutCancel(ctx), servicePhotoKey(order.ID, p.File))
		}
	}
	for _, p := range checked {
		id := uuid.NewString()
		file := id + p.ext
		if err := p.put(ctx, s.store, servicePhotoKey(order.ID, file)); err != nil {
			cleanup()
			return nil, err
		}
		photos = append(photos, models.ServicePhoto{ID: id, OrderID: order.ID, UploaderID: userID, Stage: stage, File: file})
	}

	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Lock the order so parallel uploads can't pass the limit together, and
		// re-check the stage against the status as it is now.
		var current models.Order
		if err := forUpdate(tx).First(&current, "id = ?", order.ID).Error; err != nil {
			return err
		}
		if now, err := photoStage(current, userID, role); err != nil || now != stage {
			return errChanged
		}
		var count int64
		if err := tx.Model(&models.ServicePhoto{}).Where("order_id = ? AND stage = ?", order.ID, stage).Count(&count).Error; err != nil {
			return err
		}
		if left := models.MaxPhotosPerStage - int(count); len(photos) > left {
			return httpx.ValidationError(fmt.Sprintf("limite de %d fotos por etapa; ainda cabem %d", models.MaxPhotosPerStage, max(left, 0)))
		}
		return tx.Create(&photos).Error
	})
	if err != nil {
		cleanup()
		return nil, asHTTPError(err)
	}
	return photos, nil
}

// ServicePhoto opens a photo for the order's customer, its Washer or an admin.
func (s *CompletionService) ServicePhoto(ctx context.Context, userID string, role models.Role, orderID, photoID string) (*storage.Object, error) {
	notFound := httpx.NotFound("foto não encontrada")
	var order models.Order
	if err := s.db.WithContext(ctx).Select("id", "customer_id", "provider_id").First(&order, "id = ?", orderID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, notFound
		}
		return nil, httpx.Internal(err)
	}
	allowed := role == models.RoleAdmin || order.CustomerID == userID ||
		(order.ProviderID != nil && *order.ProviderID == userID)
	if !allowed {
		return nil, notFound
	}
	var p models.ServicePhoto
	if err := s.db.WithContext(ctx).First(&p, "id = ? AND order_id = ?", photoID, orderID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, notFound
		}
		return nil, httpx.Internal(err)
	}
	obj, err := s.store.Get(ctx, servicePhotoKey(orderID, p.File))
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			return nil, notFound
		}
		return nil, httpx.Internal(err)
	}
	return obj, nil
}
