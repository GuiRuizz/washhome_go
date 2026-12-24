package services

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"fmt"
	"math/big"
	"mime/multipart"
	"path"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/washhome/api/internal/httpx"
	"github.com/washhome/api/internal/models"
	"github.com/washhome/api/internal/storage"
	"gorm.io/gorm"
)

// Completion rules: the Washer closes an order with the 6-character code the
// customer sees at the end of the service. If the customer won't share it, the
// Washer sends photos and support decides (CompletionDispute).

const (
	completionCodeAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789" // no O/0, I/1
	completionCodeLength   = 6
	maxDisputePhotos       = 6
)

var errCompletionCodeRequired = httpx.Conflict("informe o código de conclusão do cliente para finalizar o serviço")

type CompletionService struct {
	db     *gorm.DB
	orders *OrderService
	store  storage.Store
}

func NewCompletionService(db *gorm.DB, orders *OrderService, store storage.Store) *CompletionService {
	return &CompletionService{db: db, orders: orders, store: store}
}

// disputePhotoKey is where a dispute photo lives in the store; Photos keeps
// only the file name ("1.jpg").
func disputePhotoKey(disputeID, name string) string {
	return "disputes/" + disputeID + "/" + name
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
	if order.Status != models.FinalStage(order.Kind) {
		if order.Kind == models.OrderDetail {
			return nil, httpx.Conflict("o carro precisa estar a caminho da devolução")
		}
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
	// Check every photo before storing any of them.
	checked := make([]*photo, 0, len(photos))
	for _, header := range photos {
		p, err := readPhoto(header)
		if err != nil {
			return nil, err
		}
		checked = append(checked, p)
	}
	cleanup := func() {
		for _, name := range dispute.Photos {
			_ = s.store.Delete(context.WithoutCancel(ctx), disputePhotoKey(dispute.ID, name))
		}
	}
	for i, p := range checked {
		name := fmt.Sprintf("%d%s", i+1, p.ext)
		if err := p.put(ctx, s.store, disputePhotoKey(dispute.ID, name)); err != nil {
			cleanup()
			return nil, err
		}
		dispute.Photos = append(dispute.Photos, name)
	}
	if err := s.db.WithContext(ctx).Create(&dispute).Error; err != nil {
		cleanup()
		return nil, httpx.Internal(err)
	}
	return &dispute, nil
}

// Photo opens a dispute photo; only the Washer who sent it and admins may see it.
func (s *CompletionService) Photo(ctx context.Context, userID string, role models.Role, disputeID string, index int) (*storage.Object, error) {
	var dispute models.CompletionDispute
	if err := s.db.WithContext(ctx).First(&dispute, "id = ?", disputeID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, httpx.NotFound("foto não encontrada")
		}
		return nil, httpx.Internal(err)
	}
	if role != models.RoleAdmin && dispute.ProviderID != userID {
		return nil, httpx.NotFound("foto não encontrada")
	}
	if index < 1 || index > len(dispute.Photos) {
		return nil, httpx.NotFound("foto não encontrada")
	}
	obj, err := s.store.Get(ctx, disputePhotoKey(dispute.ID, path.Base(dispute.Photos[index-1])))
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			return nil, httpx.NotFound("foto não encontrada")
		}
		return nil, httpx.Internal(err)
	}
	return obj, nil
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
		Preload("Order.Photos", func(d *gorm.DB) *gorm.DB { return d.Order("created_at") }).
		Preload("Order.Items.Vehicle", func(d *gorm.DB) *gorm.DB { return d.Unscoped() }).
		Preload("Order.Items.Service").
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
