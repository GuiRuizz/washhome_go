package services

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/washhome/api/internal/dto"
	"github.com/washhome/api/internal/httpx"
	"github.com/washhome/api/internal/models"
	"github.com/washhome/api/internal/pricing"
	"github.com/washhome/api/internal/security"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Wallet rules:
//   - The balance is the sum of the provider's WalletEntry rows; nothing edits
//     a stored balance. A service credit becomes available CreditHold after
//     the order completes (window for customer complaints).
//   - Every Wednesday (Brasília) the available balance goes to the Pix key
//     (free, not counted). Manual withdrawals: FreeWithdrawalsPerWeek free per
//     week (Wednesday 00:00 to Tuesday 23:59), then WithdrawalFee each.
//   - Each currency has its own balance and they are never added or converted.
//     Pix and withdrawals on request are for BRL; on Wednesdays the others become
//     a payout that the admin sends by another means.
//   - Moving money locks the provider's profile row, so parallel requests can't
//     overdraw or dodge the free count; one-time rows carry a unique key, so
//     reruns and parallel jobs create them once.
const (
	CreditHold             = 7 * 24 * time.Hour
	FreeWithdrawalsPerWeek = 5
	WithdrawalFeePercent   = 3
	MinWithdrawalCents     = 2000
)

var brasilia = mustLoadLocation("America/Sao_Paulo")

func mustLoadLocation(name string) *time.Location {
	loc, err := time.LoadLocation(name)
	if err != nil {
		panic(err)
	}
	return loc
}

// WeekStart is the Wednesday 00:00 (Brasília) that opens t's payout week.
func WeekStart(t time.Time) time.Time {
	b := t.In(brasilia)
	back := (int(b.Weekday()) - int(time.Wednesday) + 7) % 7
	return time.Date(b.Year(), b.Month(), b.Day()-back, 0, 0, 0, 0, brasilia)
}

// WithdrawalFee is WithdrawalFeePercent of the amount, rounded half up to the cent.
func WithdrawalFee(amountCents int64) int64 {
	return (amountCents*WithdrawalFeePercent + 50) / 100
}

type WalletService struct {
	db     *gorm.DB
	sender PixSender
}

func NewWalletService(db *gorm.DB, sender PixSender) *WalletService {
	return &WalletService{db: db, sender: sender}
}

// creditOrder puts a completed, paid order's provider share in the wallet,
// once per order. Returns whether it was credited now.
func creditOrder(tx *gorm.DB, providerID, orderID string, amountCents int64, currency string, completedAt time.Time) (bool, error) {
	if amountCents <= 0 {
		return false, nil
	}
	key := "credit:" + orderID
	res := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&models.WalletEntry{
		ProviderID:  providerID,
		Kind:        models.EntryServiceCredit,
		AmountCents: amountCents,
		Currency:    currency,
		AvailableAt: completedAt.Add(CreditHold).UTC(),
		OrderID:     &orderID,
		UniqueKey:   &key,
		Note:        "Serviço " + orderID,
	})
	return res.RowsAffected == 1, res.Error
}

func (s *WalletService) balances(tx *gorm.DB, providerID, currency string, now time.Time) (total, available int64, err error) {
	var row struct{ Total, Available int64 }
	err = tx.Model(&models.WalletEntry{}).
		Select("COALESCE(SUM(amount_cents), 0) AS total, COALESCE(SUM(CASE WHEN available_at <= ? THEN amount_cents ELSE 0 END), 0) AS available", now.UTC()).
		Where("provider_id = ? AND currency = ?", providerID, currency).Scan(&row).Error
	return row.Total, row.Available, err
}

// manualThisWeek counts the withdrawals that use up a free slot (failed ones
// give it back).
func (s *WalletService) manualThisWeek(tx *gorm.DB, providerID string, now time.Time) (int, error) {
	var n int64
	err := tx.Model(&models.WalletPayout{}).
		Where("provider_id = ? AND kind = ? AND status <> ? AND created_at >= ?", providerID, models.PayoutManual, models.PayoutFailed, WeekStart(now).UTC()).
		Count(&n).Error
	return int(n), err
}

// lockProvider locks the provider's profile row until the transaction ends.
func lockProvider(tx *gorm.DB, providerID string) (*models.ProviderProfile, error) {
	var profile models.ProviderProfile
	if err := forUpdate(tx).First(&profile, "user_id = ?", providerID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, httpx.NotFound("prestador não encontrado")
		}
		return nil, err
	}
	return &profile, nil
}

func (s *WalletService) Summary(ctx context.Context, providerID string) (*dto.WalletSummary, error) {
	var profile models.ProviderProfile
	if err := s.db.WithContext(ctx).First(&profile, "user_id = ?", providerID).Error; err != nil {
		return nil, httpx.NotFound("prestador não encontrado")
	}
	now := time.Now()
	db := s.db.WithContext(ctx)
	total, available, err := s.balances(db, providerID, models.BaseCurrency, now)
	if err != nil {
		return nil, httpx.Internal(err)
	}
	used, err := s.manualThisWeek(db, providerID, now)
	if err != nil {
		return nil, httpx.Internal(err)
	}
	out := &dto.WalletSummary{
		Currency:               "brl",
		BalanceCents:           total,
		AvailableCents:         available,
		PendingCents:           total - available,
		Country:                profile.Country,
		OtherBalances:          []dto.CurrencyBalance{},
		PixKeyType:             profile.PixKeyType,
		PixKey:                 MaskPixKey(profile.PixKey),
		HasPixKey:              profile.PixKey != "",
		FreeWithdrawalsLeft:    max(FreeWithdrawalsPerWeek-used, 0),
		FreeWithdrawalsPerWeek: FreeWithdrawalsPerWeek,
		WithdrawalFeePercent:   WithdrawalFeePercent,
		MinWithdrawalCents:     MinWithdrawalCents,
		WeekStartsAt:           WeekStart(now),
		NextAutoPayoutAt:       WeekStart(now).AddDate(0, 0, 7),
	}
	var others []string
	if err := db.Model(&models.WalletEntry{}).Where("provider_id = ? AND currency <> ?", providerID, models.BaseCurrency).
		Distinct("currency").Order("currency").Pluck("currency", &others).Error; err != nil {
		return nil, httpx.Internal(err)
	}
	for _, currency := range others {
		total, available, err := s.balances(db, providerID, currency, now)
		if err != nil {
			return nil, httpx.Internal(err)
		}
		out.OtherBalances = append(out.OtherBalances, dto.CurrencyBalance{Currency: currency, BalanceCents: total, AvailableCents: available, PendingCents: total - available})
	}
	if err := db.Where("provider_id = ?", providerID).Order("created_at DESC").Limit(50).Find(&out.Entries).Error; err != nil {
		return nil, httpx.Internal(err)
	}
	if err := db.Where("provider_id = ?", providerID).Order("created_at DESC").Limit(20).Find(&out.Payouts).Error; err != nil {
		return nil, httpx.Internal(err)
	}
	return out, nil
}

// Preview tells the provider what a withdrawal of amountCents costs now.
func (s *WalletService) Preview(ctx context.Context, providerID string, amountCents int64) (*dto.PayoutPreview, error) {
	used, err := s.manualThisWeek(s.db.WithContext(ctx), providerID, time.Now())
	if err != nil {
		return nil, httpx.Internal(err)
	}
	var fee int64
	if used >= FreeWithdrawalsPerWeek {
		fee = WithdrawalFee(amountCents)
	}
	return &dto.PayoutPreview{AmountCents: amountCents, FeeCents: fee, NetCents: amountCents - fee, FreeWithdrawalsLeft: max(FreeWithdrawalsPerWeek-used, 0)}, nil
}

// RequestPayout withdraws amountCents of the available balance to the Pix key.
// A retried request with the same idempotency key returns the same payout.
func (s *WalletService) RequestPayout(ctx context.Context, providerID string, amountCents int64, idempotencyKey string) (*models.WalletPayout, error) {
	if amountCents < MinWithdrawalCents {
		return nil, httpx.ValidationError(fmt.Sprintf("o saque mínimo é de R$ %d,%02d", MinWithdrawalCents/100, MinWithdrawalCents%100))
	}
	var key *string
	if idempotencyKey != "" {
		k := "manual:" + providerID + ":" + idempotencyKey
		key = &k
		if p := s.payoutByKey(ctx, k); p != nil {
			return p, nil
		}
	}
	var payout models.WalletPayout
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		profile, err := lockProvider(tx, providerID)
		if err != nil {
			return err
		}
		if profile.PixKey == "" {
			return httpx.Forbidden("cadastre sua chave Pix para sacar")
		}
		now := time.Now()
		_, available, err := s.balances(tx, providerID, models.BaseCurrency, now)
		if err != nil {
			return err
		}
		if amountCents > available {
			return httpx.ValidationError("saldo disponível insuficiente")
		}
		used, err := s.manualThisWeek(tx, providerID, now)
		if err != nil {
			return err
		}
		var fee int64
		if used >= FreeWithdrawalsPerWeek {
			fee = WithdrawalFee(amountCents)
		}
		payout = models.WalletPayout{
			ProviderID: providerID, Kind: models.PayoutManual, Status: models.PayoutPending,
			AmountCents: amountCents, FeeCents: fee, NetCents: amountCents - fee,
			PixKeyType: profile.PixKeyType, PixKey: profile.PixKey, UniqueKey: key,
		}
		return s.debit(tx, &payout, now)
	})
	if err != nil {
		if isUniqueViolation(err) && key != nil {
			if p := s.payoutByKey(ctx, *key); p != nil {
				return p, nil
			}
		}
		return nil, asHTTPError(err)
	}
	s.submit(ctx, payout.ID)
	return s.payout(ctx, payout.ID)
}

// debit records the payout and takes it out of the balance: the net amount
// as "payout" and the fee as its own "payout_fee" line.
func (s *WalletService) debit(tx *gorm.DB, p *models.WalletPayout, now time.Time) error {
	if err := tx.Create(p).Error; err != nil {
		return err
	}
	at := now.UTC()
	entries := []models.WalletEntry{{ProviderID: p.ProviderID, Kind: models.EntryPayout, AmountCents: -p.NetCents, Currency: p.Currency, AvailableAt: at, PayoutID: &p.ID, Note: "Saque Pix"}}
	if p.Kind == models.PayoutAuto {
		entries[0].Note = "Repasse automático de quarta"
	}
	if p.FeeCents > 0 {
		entries = append(entries, models.WalletEntry{ProviderID: p.ProviderID, Kind: models.EntryPayoutFee, AmountCents: -p.FeeCents, Currency: p.Currency, AvailableAt: at, PayoutID: &p.ID,
			Note: fmt.Sprintf("Taxa de %d%% (a partir do %dº saque da semana)", WithdrawalFeePercent, FreeWithdrawalsPerWeek+1)})
	}
	return tx.Create(&entries).Error
}

// createSweep pays out everything available (Wednesday payout or a retry),
// once per unique key. Returns false when there was nothing to do.
func (s *WalletService) createSweep(ctx context.Context, providerID, currency, uniqueKey string, retryOf *string, limit int64, now time.Time) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		profile, err := lockProvider(tx, providerID)
		if err != nil {
			return err
		}
		if currency == models.BaseCurrency && profile.PixKey == "" {
			return nil
		}
		var exists int64
		if err := tx.Model(&models.WalletPayout{}).Where("unique_key = ?", uniqueKey).Count(&exists).Error; err != nil || exists > 0 {
			return err
		}
		_, available, err := s.balances(tx, providerID, currency, now)
		if err != nil {
			return err
		}
		amount := available
		if limit > 0 && limit < amount {
			amount = limit
		}
		if pricing.Major(amount, currency) < 1 { // less than R$ 1, US$ 1, ¥ 1
			return nil
		}
		payout := &models.WalletPayout{
			ProviderID: providerID, Kind: models.PayoutAuto, Status: models.PayoutPending,
			AmountCents: amount, NetCents: amount, Currency: currency, UniqueKey: &uniqueKey, RetryOf: retryOf,
		}
		if currency == models.BaseCurrency {
			payout.PixKeyType, payout.PixKey = profile.PixKeyType, profile.PixKey
		}
		return s.debit(tx, payout, now)
	})
}

// RunPayouts is the payout job: on Wednesdays (Brasília) it pays out every
// available balance; any day it resends failed payouts once and submits the
// pending ones. Safe to rerun or run on several instances at once.
func (s *WalletService) RunPayouts(ctx context.Context, now time.Time) {
	if now.In(brasilia).Weekday() == time.Wednesday {
		var providers []string
		if err := s.db.WithContext(ctx).Model(&models.ProviderProfile{}).
			Where("pix_key IS NOT NULL AND pix_key <> ''").Pluck("user_id", &providers).Error; err != nil {
			slog.Error("payout job: list providers", "error", err)
		}
		day := now.In(brasilia).Format("2006-01-02")
		for _, id := range providers {
			if err := s.createSweep(ctx, id, models.BaseCurrency, "auto:"+id+":"+day, nil, 0, now); err != nil && !isUniqueViolation(err) {
				slog.Error("payout job: wednesday payout", "provider_id", id, "error", err)
			}
		}
		var others []struct{ ProviderID, Currency string }
		if err := s.db.WithContext(ctx).Model(&models.WalletEntry{}).Where("currency <> ?", models.BaseCurrency).
			Distinct("provider_id", "currency").Find(&others).Error; err != nil {
			slog.Error("payout job: list other currencies", "error", err)
		}
		for _, o := range others {
			if err := s.createSweep(ctx, o.ProviderID, o.Currency, "auto:"+o.ProviderID+":"+day+":"+o.Currency, nil, 0, now); err != nil && !isUniqueViolation(err) {
				slog.Error("payout job: wednesday payout", "provider_id", o.ProviderID, "currency", o.Currency, "error", err)
			}
		}
	}

	// A failed payout's money is back in the wallet; send it again once (a
	// failed resend waits for the next Wednesday).
	var failed []models.WalletPayout
	if err := s.db.WithContext(ctx).Where("status = ? AND retry_of IS NULL", models.PayoutFailed).
		Where("NOT EXISTS (SELECT 1 FROM wallet_payouts r WHERE r.retry_of = wallet_payouts.id)").
		Find(&failed).Error; err != nil {
		slog.Error("payout job: list failed payouts", "error", err)
	}
	for _, f := range failed {
		id := f.ID
		if err := s.createSweep(ctx, f.ProviderID, f.Currency, "retry:"+f.ID, &id, f.AmountCents, now); err != nil && !isUniqueViolation(err) {
			slog.Error("payout job: resend", "payout_id", f.ID, "error", err)
		}
	}

	var pending []string
	if err := s.db.WithContext(ctx).Model(&models.WalletPayout{}).
		Where("status = ? AND submitted_at IS NULL", models.PayoutPending).Pluck("id", &pending).Error; err != nil {
		slog.Error("payout job: list pending payouts", "error", err)
	}
	for _, id := range pending {
		s.submit(ctx, id)
	}
}

// RunPayoutsEvery calls RunPayouts every interval until ctx ends.
func (s *WalletService) RunPayoutsEvery(ctx context.Context, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.RunPayouts(ctx, time.Now())
		}
	}
}

// submit hands a pending payout to the Pix sender exactly once.
func (s *WalletService) submit(ctx context.Context, payoutID string) {
	res := s.db.WithContext(ctx).Model(&models.WalletPayout{}).
		Where("id = ? AND status = ? AND submitted_at IS NULL", payoutID, models.PayoutPending).
		Update("submitted_at", time.Now().UTC())
	if res.Error != nil || res.RowsAffected == 0 {
		return
	}
	p, err := s.payout(ctx, payoutID)
	if err != nil {
		return
	}
	sent, ref, err := s.sender.Send(ctx, *p)
	switch {
	case err != nil:
		if _, ferr := s.MarkFailed(ctx, payoutID, err.Error()); ferr != nil {
			slog.Error("payout: mark failed", "payout_id", payoutID, "error", ferr)
		}
	case sent:
		if _, serr := s.MarkSent(ctx, payoutID, ref); serr != nil {
			slog.Error("payout: mark sent", "payout_id", payoutID, "error", serr)
		}
	}
}

// MarkSent records that the Pix arrived.
func (s *WalletService) MarkSent(ctx context.Context, payoutID, ref string) (*models.WalletPayout, error) {
	res := s.db.WithContext(ctx).Model(&models.WalletPayout{}).
		Where("id = ? AND status = ?", payoutID, models.PayoutPending).
		Updates(map[string]interface{}{"status": models.PayoutSent, "sent_at": time.Now().UTC(), "provider_ref": ref})
	if res.Error != nil {
		return nil, httpx.Internal(res.Error)
	}
	if res.RowsAffected == 0 {
		return nil, httpx.Conflict("este saque não está mais pendente")
	}
	return s.payout(ctx, payoutID)
}

// MarkFailed records a failed Pix and returns the whole amount (fee included)
// to the wallet; the job resends it.
func (s *WalletService) MarkFailed(ctx context.Context, payoutID, reason string) (*models.WalletPayout, error) {
	if len(reason) > 255 {
		reason = reason[:255]
	}
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var p models.WalletPayout
		if err := tx.First(&p, "id = ?", payoutID).Error; err != nil {
			return httpx.NotFound("saque não encontrado")
		}
		now := time.Now().UTC()
		res := tx.Model(&models.WalletPayout{}).Where("id = ? AND status = ?", payoutID, models.PayoutPending).
			Updates(map[string]interface{}{"status": models.PayoutFailed, "failed_at": now, "failure_reason": reason})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return httpx.Conflict("este saque não está mais pendente")
		}
		key := "reversal:" + p.ID
		return tx.Create(&models.WalletEntry{
			ProviderID: p.ProviderID, Kind: models.EntryPayoutReversal, AmountCents: p.AmountCents, Currency: p.Currency,
			AvailableAt: now, PayoutID: &p.ID, UniqueKey: &key, Note: "Pix não enviado; valor devolvido à carteira",
		}).Error
	})
	if err != nil {
		return nil, asHTTPError(err)
	}
	return s.payout(ctx, payoutID)
}

// ListPayouts is the admin queue of Pix transfers.
func (s *WalletService) ListPayouts(ctx context.Context, status string) ([]models.WalletPayout, error) {
	q := s.db.WithContext(ctx).Preload("Provider").Order("created_at ASC").Limit(200)
	if status != "" {
		q = q.Where("status = ?", status)
	}
	var out []models.WalletPayout
	if err := q.Find(&out).Error; err != nil {
		return nil, httpx.Internal(err)
	}
	return out, nil
}

func (s *WalletService) payout(ctx context.Context, id string) (*models.WalletPayout, error) {
	var p models.WalletPayout
	if err := s.db.WithContext(ctx).First(&p, "id = ?", id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, httpx.NotFound("saque não encontrado")
		}
		return nil, httpx.Internal(err)
	}
	return &p, nil
}

func (s *WalletService) payoutByKey(ctx context.Context, key string) *models.WalletPayout {
	var p models.WalletPayout
	if err := s.db.WithContext(ctx).First(&p, "unique_key = ?", key).Error; err != nil {
		return nil
	}
	return &p
}

// SetPixKey sets or replaces the provider's Pix key after checking the
// password, and records the change.
func (s *WalletService) SetPixKey(ctx context.Context, providerID string, kind models.PixKeyType, key, password string) error {
	normalized, err := NormalizePixKey(kind, key)
	if err != nil {
		return err
	}
	var user models.User
	if err := s.db.WithContext(ctx).Select("id", "password_hash").First(&user, "id = ?", providerID).Error; err != nil {
		return httpx.NotFound("usuário não encontrado")
	}
	if user.PasswordHash == "" || !security.CheckPassword(user.PasswordHash, password) {
		return httpx.Forbidden("senha incorreta")
	}
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		profile, err := lockProvider(tx, providerID)
		if err != nil {
			return err
		}
		if profile.PixKey == normalized && profile.PixKeyType == kind {
			return nil
		}
		if err := tx.Create(&models.PixKeyChange{
			ProviderID: providerID, KeyType: kind, OldKey: MaskPixKey(profile.PixKey), NewKey: MaskPixKey(normalized),
		}).Error; err != nil {
			return err
		}
		return tx.Model(&models.ProviderProfile{}).Where("user_id = ?", providerID).
			Updates(map[string]interface{}{"pix_key_type": kind, "pix_key": normalized}).Error
	})
	if err != nil {
		return asHTTPError(err)
	}
	return nil
}

// errNoPixKey blocks a provider without a Pix key from taking work.
var errNoPixKey = httpx.Forbidden("cadastre sua chave Pix para ficar disponível e aceitar serviços")

// RequirePixKey fails for providers in Brazil that have no Pix key yet.
func RequirePixKey(ctx context.Context, db *gorm.DB, providerID string) error {
	var profile models.ProviderProfile
	if err := db.WithContext(ctx).Select("pix_key", "country").First(&profile, "user_id = ?", providerID).Error; err != nil {
		return httpx.Forbidden("conclua seu cadastro de prestador primeiro")
	}
	if profile.PixKey == "" && profile.Country == models.BaseCountry {
		return errNoPixKey
	}
	return nil
}
