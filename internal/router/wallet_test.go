package router_test

import (
	"context"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/washhome/api/internal/models"
	"github.com/washhome/api/internal/services"
	"gorm.io/gorm"
)

// newWasher registers a provider and gives them a Pix key, so they can work.
func newWasher(t *testing.T, h http.Handler, email, phone string) string {
	t.Helper()
	token := accessToken(t, dataObject(t, do(t, h, http.MethodPost, "/api/v1/auth/register", "", map[string]any{
		"name": "Outro Washer", "email": email, "phone": phone, "password": "secret123", "role": "provider",
	}, http.StatusCreated)))
	do(t, h, http.MethodPut, "/api/v1/provider/pix-key", token, map[string]any{"keyType": "email", "key": email, "password": "secret123"}, http.StatusOK)
	do(t, h, http.MethodPost, "/api/v1/provider/me/availability", token, map[string]any{"isAvailable": true}, http.StatusOK)
	return token
}

func TestMultiCarOrderTotalsAndPhotosPerCar(t *testing.T) {
	h, _, _ := newTestEnv(t)
	customer := accessToken(t, login(t, h, "demo@washhome.com", "123456"))
	washer := accessToken(t, login(t, h, "provider@washhome.com", "123456"))
	sedan := dataArray(t, do(t, h, http.MethodGet, "/api/v1/vehicles", customer, nil, http.StatusOK))[0].(map[string]any)["id"]
	suv := dataObject(t, do(t, h, http.MethodPost, "/api/v1/vehicles", customer, map[string]any{
		"brand": "Jeep", "model": "Compass", "color": "Preto", "plate": "SUV-1A23", "type": "suv",
	}, http.StatusCreated))["id"]
	address := dataArray(t, do(t, h, http.MethodGet, "/api/v1/addresses", customer, nil, http.StatusOK))[0].(map[string]any)["id"]
	order := func(items []map[string]any, want int) map[string]any {
		return do(t, h, http.MethodPost, "/api/v1/orders", customer, map[string]any{
			"addressId": address, "items": items, "scheduledAt": nextValidSchedule(), "paymentMethod": "pix", "couponCode": "BEMVINDO10",
		}, want)
	}

	// Each car by its own rule; the coupon on the sum.
	// sedan: round(7000 x 1.15) + 4000 = 12050; suv: round(4000 x 1.3) = 5200.
	// 17250 - 10% (1725) = 15525. Client-sent prices don't exist.
	created := dataObject(t, order([]map[string]any{
		{"vehicleId": sedan, "serviceId": "srv-completa", "addOnIds": []string{"add-motor"}},
		{"vehicleId": suv, "serviceId": "srv-simples"},
	}, http.StatusCreated))
	if created["priceCents"].(float64) != 17250 || created["discountCents"].(float64) != 1725 || created["totalCents"].(float64) != 15525 {
		t.Fatalf("unexpected totals: price=%v discount=%v total=%v", created["priceCents"], created["discountCents"], created["totalCents"])
	}
	items := created["items"].([]any)
	if len(items) != 2 || items[0].(map[string]any)["priceCents"].(float64) != 12050 || items[1].(map[string]any)["priceCents"].(float64) != 5200 {
		t.Fatalf("unexpected items: %#v", items)
	}
	if len(items[0].(map[string]any)["addOns"].([]any)) != 1 || len(items[1].(map[string]any)["addOns"].([]any)) != 0 {
		t.Fatalf("add-ons not on their car: %#v", items)
	}

	// Limits: the same car twice, more than 5 cars, no cars.
	order([]map[string]any{{"vehicleId": sedan, "serviceId": "srv-simples"}, {"vehicleId": sedan, "serviceId": "srv-completa"}}, http.StatusUnprocessableEntity)
	six := make([]map[string]any, 6)
	for i := range six {
		six[i] = map[string]any{"vehicleId": fmt.Sprint("v", i), "serviceId": "srv-simples"}
	}
	order(six, http.StatusUnprocessableEntity)
	do(t, h, http.MethodPost, "/api/v1/orders", customer, map[string]any{
		"addressId": address, "scheduledAt": nextValidSchedule(), "paymentMethod": "pix",
	}, http.StatusUnprocessableEntity)

	// The Washer sees every car before accepting the whole order.
	id := created["id"].(string)
	var listed map[string]any
	for _, o := range dataArray(t, do(t, h, http.MethodGet, "/api/v1/provider/orders/available", washer, nil, http.StatusOK)) {
		if o.(map[string]any)["id"] == id {
			listed = o.(map[string]any)
		}
	}
	if listed == nil || len(listed["items"].([]any)) != 2 {
		t.Fatalf("washer should see both cars: %#v", listed)
	}

	// Photos belong to one car; the limit is per car.
	if code, _ := postPhotos(h, id, customer, tinyPNG); code != http.StatusUnprocessableEntity {
		t.Fatalf("photo without car on a multi-car order: %d", code)
	}
	carA, carB := items[0].(map[string]any)["id"].(string), items[1].(map[string]any)["id"].(string)
	five := [][]byte{tinyPNG, tinyPNG, tinyPNG, tinyPNG, tinyPNG}
	if code, _ := postItemPhotos(h, id, carA, customer, five...); code != http.StatusCreated {
		t.Fatalf("5 photos of car A: %d", code)
	}
	if code, _ := postItemPhotos(h, id, carA, customer, tinyPNG); code != http.StatusUnprocessableEntity {
		t.Fatalf("6th photo of car A: %d", code)
	}
	code, body := postItemPhotos(h, id, carB, customer, tinyPNG)
	if code != http.StatusCreated {
		t.Fatalf("photo of car B: %d", code)
	}
	perCar := map[string]int{}
	for _, p := range body["photos"].([]any) {
		perCar[p.(map[string]any)["orderItemId"].(string)]++
	}
	if perCar[carA] != 5 || perCar[carB] != 1 {
		t.Fatalf("photos per car: %#v", perCar)
	}
}

func TestMultiCarRefundReturnsTheWholeTotal(t *testing.T) {
	e := newDeadlineEnv(t)
	suv := dataObject(t, do(t, e.h, http.MethodPost, "/api/v1/vehicles", e.customer, map[string]any{
		"brand": "Jeep", "model": "Compass", "color": "Preto", "plate": "SUV-1A23", "type": "suv",
	}, http.StatusCreated))["id"]
	order := e.order(t, map[string]any{"kind": "on_demand", "vehicleId": nil, "serviceId": nil, "items": []map[string]any{
		{"vehicleId": e.vehicleID, "serviceId": "srv-simples"},
		{"vehicleId": suv, "serviceId": "srv-premium"},
	}})
	id, total := order["id"].(string), order["totalCents"].(float64)
	if total != 4600+14300 { // round(4000x1.15) + round(11000x1.3)
		t.Fatalf("unexpected total %v", total)
	}
	do(t, e.h, http.MethodPost, "/api/v1/orders/"+id+"/payment-intent", e.customer, map[string]any{}, http.StatusCreated)
	e.stripe.succeed()
	do(t, e.h, http.MethodGet, "/api/v1/orders/"+id+"/payment", e.customer, nil, http.StatusOK)

	do(t, e.h, http.MethodPost, "/api/v1/orders/"+id+"/cancel", e.customer, map[string]any{}, http.StatusOK)
	// The charge was the whole total and the refund is the whole charge (no amount = full).
	if e.stripe.amounts["pi_1"] != fmt.Sprint(total) || e.stripe.refunds.Load() != 1 {
		t.Fatalf("charged %q, refunds %d", e.stripe.amounts["pi_1"], e.stripe.refunds.Load())
	}
	if p := e.get(t, id); p["paymentStatus"] != "refunded" {
		t.Fatalf("payment not refunded: %v", p["paymentStatus"])
	}
}

func TestProviderWithoutPixKeyCannotWork(t *testing.T) {
	h, _, db := newTestEnv(t)
	customer := accessToken(t, login(t, h, "demo@washhome.com", "123456"))
	order := newWashOrder(t, h, customer, nil).data["id"].(string)
	token := accessToken(t, dataObject(t, do(t, h, http.MethodPost, "/api/v1/auth/register", "", map[string]any{
		"name": "Novo Washer", "email": "novo@example.com", "phone": "11988880000", "password": "secret123", "role": "provider",
	}, http.StatusCreated)))

	me := dataObject(t, do(t, h, http.MethodGet, "/api/v1/provider/me", token, nil, http.StatusOK))
	if me["isAvailable"] != false || me["hasPixKey"] != false {
		t.Fatalf("new washer should start unavailable without a key: %#v", me)
	}
	do(t, h, http.MethodPost, "/api/v1/provider/me/availability", token, map[string]any{"isAvailable": true}, http.StatusForbidden)
	do(t, h, http.MethodPatch, "/api/v1/provider/me", token, map[string]any{"isAvailable": true}, http.StatusForbidden)
	do(t, h, http.MethodGet, "/api/v1/provider/orders/available", token, nil, http.StatusForbidden)
	do(t, h, http.MethodPost, "/api/v1/orders/"+order+"/accept", token, nil, http.StatusForbidden)

	// The key is validated and needs the password.
	put := func(kind, key, password string, want int) {
		do(t, h, http.MethodPut, "/api/v1/provider/pix-key", token, map[string]any{"keyType": kind, "key": key, "password": password}, want)
	}
	put("cpf", "111.111.111-11", "secret123", http.StatusUnprocessableEntity)
	put("cpf", "529.982.247-25", "errada", http.StatusForbidden)
	put("cpf", "529.982.247-25", "secret123", http.StatusOK)
	put("phone", "(11) 98765-4321", "secret123", http.StatusOK)

	do(t, h, http.MethodPost, "/api/v1/provider/me/availability", token, map[string]any{"isAvailable": true}, http.StatusOK)
	do(t, h, http.MethodPost, "/api/v1/orders/"+order+"/accept", token, nil, http.StatusOK)

	// Each change is logged, masked.
	var changes []models.PixKeyChange
	db.Order("created_at").Find(&changes)
	if len(changes) != 2 || changes[0].NewKey != "•••••••4725" || changes[1].OldKey != "•••••••4725" || changes[1].NewKey != "••••••••••4321" {
		t.Fatalf("unexpected key log: %#v", changes)
	}
	wallet := dataObject(t, do(t, h, http.MethodGet, "/api/v1/provider/wallet", token, nil, http.StatusOK))
	if wallet["pixKeyType"] != "phone" || wallet["pixKey"] != "••••••••••4321" {
		t.Fatalf("wallet shows %v %v", wallet["pixKeyType"], wallet["pixKey"])
	}
}

// walletEnv is a Washer with money in the wallet, driven through the API and
// the payout job.
type walletEnv struct {
	h      http.Handler
	db     *gorm.DB
	wallet *services.WalletService
	token  string
	id     string
}

func newWalletEnv(t *testing.T) *walletEnv {
	t.Helper()
	h, _, db := newTestEnv(t)
	e := &walletEnv{h: h, db: db, wallet: services.NewWalletService(db, services.ManualPix{})}
	e.token = accessToken(t, login(t, h, "provider@washhome.com", "123456"))
	var user models.User
	db.First(&user, "email = ?", "provider@washhome.com")
	e.id = user.ID
	return e
}

// credit adds amount to the wallet, available from availableAt.
func (e *walletEnv) credit(t *testing.T, amount int64, availableAt time.Time) {
	t.Helper()
	if err := e.db.Create(&models.WalletEntry{ProviderID: e.id, Kind: models.EntryAdjustment, AmountCents: amount, AvailableAt: availableAt.UTC()}).Error; err != nil {
		t.Fatal(err)
	}
}

func (e *walletEnv) summary(t *testing.T) map[string]any {
	t.Helper()
	return dataObject(t, do(t, e.h, http.MethodGet, "/api/v1/provider/wallet", e.token, nil, http.StatusOK))
}

func (e *walletEnv) withdraw(amount int64, key string) (int, map[string]any) {
	return send(e.h, http.MethodPost, "/api/v1/provider/wallet/payouts", e.token, map[string]any{"amountCents": amount}, map[string]string{"Idempotency-Key": key})
}

func TestCompletedOrderCreditsWalletOnce(t *testing.T) {
	e := newDeadlineEnv(t)
	id, _ := e.paidOnDemand(t)
	do(t, e.h, http.MethodPost, "/api/v1/orders/"+id+"/accept", e.washer, nil, http.StatusOK)
	for range 3 {
		do(t, e.h, http.MethodPost, "/api/v1/orders/"+id+"/advance", e.washer, nil, http.StatusOK)
	}
	completeWithCode(t, e.h, id, e.customer, e.washer)
	var order models.Order
	e.db.First(&order, "id = ?", id)
	// Settling again (as the payment webhook would) must not credit twice.
	if err := services.NewPaymentService(e.db, e.cfg, services.NewCatalogService(e.db)).SettleOrder(context.Background(), &order); err != nil {
		t.Fatal(err)
	}
	wallet := dataObject(t, do(t, e.h, http.MethodGet, "/api/v1/provider/wallet", e.washer, nil, http.StatusOK))
	share := order.TotalCents - (order.TotalCents*15+50)/100 // the platform keeps 15%
	if wallet["pendingCents"].(float64) != float64(share) || wallet["availableCents"].(float64) != 0 || len(wallet["entries"].([]any)) != 1 {
		t.Fatalf("want %d pending, got %#v", share, wallet)
	}
	if at := wallet["entries"].([]any)[0].(map[string]any)["availableAt"].(string); at < order.CompletedAt.Add(services.CreditHold-time.Minute).UTC().Format(time.RFC3339) {
		t.Fatalf("credit available too early: %s", at)
	}
}

func TestFiveFreeWithdrawalsThenFee(t *testing.T) {
	e := newWalletEnv(t)
	e.credit(t, 50000, time.Now().Add(-time.Hour))
	e.credit(t, 99999, time.Now().Add(time.Hour)) // still pending: can't be withdrawn

	if code, _ := e.withdraw(services.MinWithdrawalCents-1, "min"); code != http.StatusUnprocessableEntity {
		t.Fatalf("below minimum: %d", code)
	}
	if code, _ := e.withdraw(50001, "over"); code != http.StatusUnprocessableEntity {
		t.Fatalf("over the available balance: %d", code)
	}
	for i := range 5 {
		code, p := e.withdraw(2000, fmt.Sprint("free-", i))
		if code != http.StatusCreated || p["feeCents"].(float64) != 0 || p["netCents"].(float64) != 2000 || p["status"] != "pending" {
			t.Fatalf("free withdrawal %d: %d %#v", i+1, code, p)
		}
	}
	// A retried request is the same withdrawal.
	if _, p := e.withdraw(2000, "free-4"); e.summary(t)["freeWithdrawalsLeft"].(float64) != 0 || p["netCents"].(float64) != 2000 {
		t.Fatal("retry made a new withdrawal")
	}

	// The 6th: preview, then 3% rounded half up as its own statement line.
	preview := dataObject(t, do(t, e.h, http.MethodGet, "/api/v1/provider/wallet/preview?amountCents=3350", e.token, nil, http.StatusOK))
	if preview["feeCents"].(float64) != 101 || preview["netCents"].(float64) != 3249 { // 3350 x 3% = 100.5 -> 101
		t.Fatalf("unexpected preview: %#v", preview)
	}
	code, p := e.withdraw(3350, "paid")
	if code != http.StatusCreated || p["feeCents"].(float64) != 101 || p["netCents"].(float64) != 3249 {
		t.Fatalf("6th withdrawal: %d %#v", code, p)
	}
	var fee models.WalletEntry
	e.db.First(&fee, "kind = ?", models.EntryPayoutFee)
	if fee.AmountCents != -101 {
		t.Fatalf("fee line: %#v", fee)
	}
	s := e.summary(t)
	if s["availableCents"].(float64) != 50000-5*2000-3350 || s["pendingCents"].(float64) != 99999 {
		t.Fatalf("balances: %#v", s)
	}

	// A failed Pix returns all of it, fee included, and frees the slot.
	if _, err := e.wallet.MarkFailed(context.Background(), p["id"].(string), "chave inexistente"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.wallet.MarkFailed(context.Background(), p["id"].(string), "de novo"); err == nil {
		t.Fatal("a payout can fail only once")
	}
	if s := e.summary(t); s["availableCents"].(float64) != 50000-5*2000 || s["freeWithdrawalsLeft"].(float64) != 0 {
		t.Fatalf("after failure: %#v", s)
	}
}

func TestWithdrawalFeeRounding(t *testing.T) {
	for amount, want := range map[int64]int64{2000: 60, 2016: 60, 2017: 61, 2050: 62, 3350: 101, 100000: 3000} {
		if got := services.WithdrawalFee(amount); got != want {
			t.Errorf("fee(%d) = %d, want %d", amount, got, want)
		}
	}
}

func TestConcurrentWithdrawalsNeverOverdraw(t *testing.T) {
	e := newWalletEnv(t)
	e.credit(t, 10000, time.Now().Add(-time.Hour))
	results := parallel(8, func(i int) result {
		code, data := e.withdraw(3000, fmt.Sprint("k", i))
		return result{code, data}
	})
	ok := 0
	for _, r := range results {
		switch r.code {
		case http.StatusCreated:
			ok++
		case http.StatusUnprocessableEntity:
		default:
			t.Fatalf("unexpected status %d", r.code)
		}
	}
	if s := e.summary(t); ok != 3 || s["availableCents"].(float64) != 1000 {
		t.Fatalf("%d withdrawals went through, balance %v", ok, s["availableCents"])
	}
}

func TestWednesdayPayoutRunsOnceAndRetriesFailures(t *testing.T) {
	e := newWalletEnv(t)
	ctx := context.Background()
	// Last week's Wednesday 10:00 BRT: everything below is in the past.
	wednesday := services.WeekStart(time.Now()).AddDate(0, 0, -7).Add(10 * time.Hour)
	e.credit(t, 12345, wednesday.Add(-time.Hour))
	e.credit(t, 500, wednesday.Add(time.Hour)) // not available yet that day

	e.wallet.RunPayouts(ctx, wednesday.Add(-24*time.Hour)) // Tuesday: nothing
	parallel(4, func(int) bool { e.wallet.RunPayouts(ctx, wednesday); return true })
	e.wallet.RunPayouts(ctx, wednesday.Add(time.Hour))

	var payouts []models.WalletPayout
	e.db.Order("created_at").Find(&payouts)
	if len(payouts) != 1 || payouts[0].Kind != models.PayoutAuto || payouts[0].AmountCents != 12345 || payouts[0].FeeCents != 0 || payouts[0].PixKey != "provider@washhome.com" {
		t.Fatalf("unexpected payouts: %#v", payouts)
	}
	// Doesn't use a free withdrawal.
	if s := e.summary(t); s["freeWithdrawalsLeft"].(float64) != 5 {
		t.Fatalf("auto payout counted: %#v", s["freeWithdrawalsLeft"])
	}

	// Pix failed: money back, sent again once by the next run, not more.
	if _, err := e.wallet.MarkFailed(ctx, payouts[0].ID, "banco recusou"); err != nil {
		t.Fatal(err)
	}
	// The reversal is stamped with the real clock, so resend on the real clock
	// (a day ahead if today is Wednesday, to keep this week's payout out of it).
	later := time.Now()
	if brt, _ := time.LoadLocation("America/Sao_Paulo"); later.In(brt).Weekday() == time.Wednesday {
		later = later.Add(24 * time.Hour)
	}
	e.wallet.RunPayouts(ctx, later)
	e.wallet.RunPayouts(ctx, later.Add(time.Hour))
	payouts = nil
	e.db.Order("created_at").Find(&payouts)
	if len(payouts) != 2 || payouts[1].RetryOf == nil || *payouts[1].RetryOf != payouts[0].ID || payouts[1].AmountCents != 12345 {
		t.Fatalf("expected one resend: %#v", payouts)
	}
	if _, err := e.wallet.MarkSent(ctx, payouts[1].ID, "E123"); err != nil {
		t.Fatal(err)
	}
	if s := e.summary(t); s["availableCents"].(float64) != 500 {
		t.Fatalf("balance after payout: %#v", s)
	}
}

func TestFreeWithdrawalsResetOnWednesday(t *testing.T) {
	e := newWalletEnv(t)
	e.credit(t, 100000, time.Now().Add(-time.Hour))
	lastWeek := services.WeekStart(time.Now()).Add(-time.Minute) // Tuesday 23:59 of last week
	for range 5 {
		if err := e.db.Create(&models.WalletPayout{ProviderID: e.id, Kind: models.PayoutManual, Status: models.PayoutSent,
			AmountCents: 2000, NetCents: 2000, PixKeyType: models.PixKeyEmail, PixKey: "x@y.com", CreatedAt: lastWeek.UTC()}).Error; err != nil {
			t.Fatal(err)
		}
	}
	if s := e.summary(t); s["freeWithdrawalsLeft"].(float64) != 5 {
		t.Fatalf("last week's withdrawals counted: %v", s["freeWithdrawalsLeft"])
	}
	if _, p := e.withdraw(2000, "new-week"); p["feeCents"].(float64) != 0 {
		t.Fatalf("first withdrawal of the week charged: %#v", p)
	}
}

func TestWalletLedgerIsImmutable(t *testing.T) {
	e := newWalletEnv(t)
	e.credit(t, 1000, time.Now())
	var entry models.WalletEntry
	e.db.First(&entry)
	if err := e.db.Model(&entry).Update("amount_cents", 999999).Error; err == nil {
		t.Fatal("entry was updated")
	}
	if err := e.db.Delete(&entry).Error; err == nil {
		t.Fatal("entry was deleted")
	}
}

// postItemPhotos uploads photos of one car of the order.
func postItemPhotos(h http.Handler, orderID, itemID, token string, files ...[]byte) (int, map[string]any) {
	return postPhotosWith(h, orderID, token, map[string]string{"itemId": itemID}, files...)
}
