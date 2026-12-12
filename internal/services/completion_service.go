package services

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"fmt"
	"io"
	"math/big"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/washhome/api/internal/httpx"
	"github.com/washhome/api/internal/models"
	"gorm.io/gorm"
)

// Completion rules: the Washer closes an order with the 6-character code the
// customer sees at the end of the service. If the customer won't share it, the
// Washer sends photos and support decides (CompletionDispute).

const (
	completionCodeAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789" // no O/0, I/1
	completionCodeLength   = 6
	maxDisputePhotos       = 6
	maxDisputePhotoBytes   = 5 << 20
)

var errCompletionCodeRequired = httpx.Conflict("informe o código de conclusão do cliente para finalizar o serviço")

var allowedPhotoTypes = map[string]string{
	"image/jpeg": ".jpg",
	"image/png":  ".png",
	"image/webp": ".webp",
}

type CompletionService struct {
	db        *gorm.DB
	orders    *OrderService
	uploadDir string
}

func NewCompletionService(db *gorm.DB, orders *OrderService, uploadDir string) *CompletionService {
	if uploadDir == "" {
		uploadDir = "uploads"
	}
	return &CompletionService{db: db, orders: orders, uploadDir: uploadDir}
}

func newCompletionCode() (string, error) {
	max := big.NewInt(int64(len(completionCodeAlphabet)))
	code := make([]byte, completionCodeLength)
	for i := range code {
		n, err := rand.Int(rand.Reader, max)
		if err != nil {
			return "", err
		}
		code[i] = completionCodeAlphabet[n.Int64()]
	}
	return string(code), nil
}

// EnsureCode returns the order's completion code, creating it for orders made
// before codes existed.
func (s *CompletionService) EnsureCode(ctx context.Context, order *models.Order) (string, error) {
	if order.CompletionCode != "" {
		return order.CompletionCode, nil
	}
	code, err := newCompletionCode()
	if err != nil {
		return "", httpx.Internal(err)
	}
	// Only fill an empty code, so concurrent requests agree on one value.
	if err := s.db.WithContext(ctx).Model(&models.Order{}).
		Where("id = ? AND (completion_code = '' OR completion_code IS NULL)", order.ID).
		Update("completion_code", code).Error; err != nil {
		return "", httpx.Internal(err)
	}
	var stored models.Order
	if err := s.db.WithContext(ctx).Select("completion_code").First(&stored, "id = ?", order.ID).Error; err != nil {
		return "", httpx.Internal(err)
	}
	order.CompletionCode = stored.CompletionCode
	return stored.CompletionCode, nil
}

func (s *CompletionService) loadAssigned(ctx context.Context, providerID, orderID string) (*models.Order, error) {
	var order models.Order
	if err := s.db.WithContext(ctx).First(&order, "id = ?", orderID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, httpx.NotFound("pedido não encontrado")
		}
		return nil, httpx.Internal(err)
	}
	if err := ensureAssignedProvider(order, providerID); err != nil {
		return nil, err
	}
	if order.Status != models.OrderWashing {
		return nil, httpx.Conflict("o serviço precisa estar em andamento (lavando)")
	}
	return &order, nil
}

// Complete closes the order when the Washer enters the customer's code.
func (s *CompletionService) Complete(ctx context.Context, providerID, orderID, code string) (*models.Order, error) {
	order, err := s.loadAssigned(ctx, providerID, orderID)
	if err != nil {
		return nil, err
	}
	expected, err := s.EnsureCode(ctx, order)
	if err != nil {
		return nil, err
	}

	// Count the attempt atomically before comparing, so parallel guesses can't
	// get past the limit.
	res := s.db.WithContext(ctx).Model(&models.Order{}).
		Where("id = ? AND completion_attempts < ?", order.ID, models.MaxCompletionAttempts).
		UpdateColumn("completion_attempts", gorm.Expr("completion_attempts + 1"))
	if res.Error != nil {
		return nil, httpx.Internal(res.Error)
	}
	if res.RowsAffected == 0 {
		return nil, httpx.Forbidden("código bloqueado após muitas tentativas; envie fotos para análise do suporte")
	}

	given := strings.ToUpper(strings.TrimSpace(code))
	if subtle.ConstantTimeCompare([]byte(given), []byte(expected)) != 1 {
		left := models.MaxCompletionAttempts - (order.CompletionAttempts + 1)
		if left <= 0 {
			return nil, httpx.Forbidden("código incorreto; o código foi bloqueado e o pedido só pode ser concluído pelo suporte")
		}
		return nil, httpx.ValidationError(fmt.Sprintf("código incorreto; restam %d tentativas", left))
	}

	// A pending dispute is no longer needed once the customer shared the code.
	if err := s.db.WithContext(ctx).Model(&models.CompletionDispute{}).
		Where("order_id = ? AND status = ?", order.ID, models.DisputePending).
		Updates(map[string]interface{}{
			"status":      models.DisputeClosed,
			"review_note": "Pedido concluído com o código do cliente.",
			"reviewed_at": time.Now(),
		}).Error; err != nil {
		return nil, httpx.Internal(err)
	}
	return s.orders.applyStatus(ctx, order, models.OrderCompleted)
}

// OpenDispute stores the Washer's photos and reason for support to review.
func (s *CompletionService) OpenDispute(ctx context.Context, providerID, orderID, reason string, photos []*multipart.FileHeader) (*models.CompletionDispute, error) {
	order, err := s.loadAssigned(ctx, providerID, orderID)
	if err != nil {
		return nil, err
	}
	reason = strings.TrimSpace(reason)
	if n := len([]rune(reason)); n < 10 || n > 1000 {
		return nil, httpx.ValidationError("descreva o que aconteceu (de 10 a 1000 caracteres)")
	}
	if len(photos) == 0 || len(photos) > maxDisputePhotos {
		return nil, httpx.ValidationError(fmt.Sprintf("envie de 1 a %d fotos do serviço concluído", maxDisputePhotos))
	}

	var pending int64
	if err := s.db.WithContext(ctx).Model(&models.CompletionDispute{}).
		Where("order_id = ? AND status = ?", order.ID, models.DisputePending).Count(&pending).Error; err != nil {
		return nil, httpx.Internal(err)
	}
	if pending > 0 {
		return nil, httpx.Conflict("já existe uma solicitação em análise para este pedido")
	}

	dispute := models.CompletionDispute{
		ID:         uuid.NewString(),
		OrderID:    order.ID,
		ProviderID: providerID,
		Reason:     reason,
		Status:     models.DisputePending,
	}
	dir := filepath.Join(s.uploadDir, "disputes", dispute.ID)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, httpx.Internal(err)
	}
	for i, header := range photos {
		name, err := savePhoto(header, dir, i+1)
		if err != nil {
			os.RemoveAll(dir)
			return nil, err
		}
		dispute.Photos = append(dispute.Photos, name)
	}
	if err := s.db.WithContext(ctx).Create(&dispute).Error; err != nil {
		os.RemoveAll(dir)
		return nil, httpx.Internal(err)
	}
	return &dispute, nil
}

// savePhoto checks the real file type (not the client's claim) and writes it.
func savePhoto(header *multipart.FileHeader, dir string, index int) (string, error) {
	if header.Size > maxDisputePhotoBytes {
		return "", httpx.ValidationError("cada foto pode ter no máximo 5 MB")
	}
	src, err := header.Open()
	if err != nil {
		return "", httpx.BadRequest("não foi possível ler a foto enviada")
	}
	defer src.Close()

	head := make([]byte, 512)
	n, _ := io.ReadFull(src, head)
	ext, ok := allowedPhotoTypes[http.DetectContentType(head[:n])]
	if !ok {
		return "", httpx.ValidationError("as fotos devem ser JPG, PNG ou WebP")
	}
	name := fmt.Sprintf("%d%s", index, ext)
	dst, err := os.OpenFile(filepath.Join(dir, name), os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o640)
	if err != nil {
		return "", httpx.Internal(err)
	}
	defer dst.Close()
	if _, err := dst.Write(head[:n]); err != nil {
		return "", httpx.Internal(err)
	}
	if _, err := io.Copy(dst, io.LimitReader(src, maxDisputePhotoBytes)); err != nil {
		return "", httpx.Internal(err)
	}
	return name, nil
}

// PhotoPath returns the file of a dispute photo; only the Washer who sent it and
// admins may see it.
func (s *CompletionService) PhotoPath(ctx context.Context, userID string, role models.Role, disputeID string, index int) (string, error) {
	var dispute models.CompletionDispute
	if err := s.db.WithContext(ctx).First(&dispute, "id = ?", disputeID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return "", httpx.NotFound("foto não encontrada")
		}
		return "", httpx.Internal(err)
	}
	if role != models.RoleAdmin && dispute.ProviderID != userID {
		return "", httpx.NotFound("foto não encontrada")
	}
	if index < 1 || index > len(dispute.Photos) {
		return "", httpx.NotFound("foto não encontrada")
	}
	return filepath.Join(s.uploadDir, "disputes", dispute.ID, filepath.Base(dispute.Photos[index-1])), nil
}

// LatestDispute returns the order's most recent dispute, or nil.
func (s *CompletionService) LatestDispute(ctx context.Context, orderID string) (*models.CompletionDispute, error) {
	var dispute models.CompletionDispute
	err := s.db.WithContext(ctx).Where("order_id = ?", orderID).Order("created_at DESC").First(&dispute).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, httpx.Internal(err)
	}
	return &dispute, nil
}

func (s *CompletionService) ListDisputes(ctx context.Context, status string) ([]models.CompletionDispute, error) {
	q := s.db.WithContext(ctx).
		Preload("Order.Service").Preload("Order.Vehicle").Preload("Order.Address").Preload("Order.Customer").
		Preload("Provider").
		Order("created_at DESC").Limit(100)
	if status != "" {
		q = q.Where("status = ?", status)
	}
	var disputes []models.CompletionDispute
	if err := q.Find(&disputes).Error; err != nil {
		return nil, httpx.Internal(err)
	}
	return disputes, nil
}

// Review lets support approve (order completed, Washer paid) or reject a dispute.
func (s *CompletionService) Review(ctx context.Context, adminID, disputeID string, approve bool, note string) (*models.CompletionDispute, error) {
	note = strings.TrimSpace(note)
	if !approve && note == "" {
		return nil, httpx.ValidationError("explique ao Washer o motivo da recusa")
	}
	var dispute models.CompletionDispute
	if err := s.db.WithContext(ctx).First(&dispute, "id = ?", disputeID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, httpx.NotFound("solicitação não encontrada")
		}
		return nil, httpx.Internal(err)
	}
	if dispute.Status != models.DisputePending {
		return nil, httpx.Conflict("esta solicitação já foi analisada")
	}
	var order models.Order
	if err := s.db.WithContext(ctx).First(&order, "id = ?", dispute.OrderID).Error; err != nil {
		return nil, httpx.Internal(err)
	}
	if approve && order.Status != models.OrderWashing {
		return nil, httpx.Conflict("o pedido não está mais em andamento")
	}

	status := models.DisputeRejected
	if approve {
		status = models.DisputeApproved
	}
	now := time.Now()
	res := s.db.WithContext(ctx).Model(&models.CompletionDispute{}).
		Where("id = ? AND status = ?", dispute.ID, models.DisputePending).
		Updates(map[string]interface{}{"status": status, "reviewer_id": adminID, "review_note": note, "reviewed_at": now})
	if res.Error != nil {
		return nil, httpx.Internal(res.Error)
	}
	if res.RowsAffected == 0 {
		return nil, httpx.Conflict("esta solicitação já foi analisada")
	}
	if approve {
		if _, err := s.orders.applyStatus(ctx, &order, models.OrderCompleted); err != nil {
			return nil, err
		}
	}
	dispute.Status, dispute.ReviewerID, dispute.ReviewNote, dispute.ReviewedAt = status, &adminID, note, &now
	return &dispute, nil
}
