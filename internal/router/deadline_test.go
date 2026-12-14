package router_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stripe/stripe-go/v82"
	"github.com/washhome/api/internal/config"
	"github.com/washhome/api/internal/models"
	"github.com/washhome/api/internal/services"
	"gorm.io/gorm"
)

// fakeStripe answers the few Stripe calls the order flow makes and counts the
// ones that move money.
type fakeStripe struct {
	mu         sync.Mutex
	status     map[string]string // PaymentIntent id -> status
	refunds    atomic.Int32
	cancels    atomic.Int32
	failRefund atomic.Int32      // next N refunds answer 500
	amounts    map[string]string // PaymentIntent id -> amount charged
}

func newFakeStripe(t *testing.T, cfg *config.Config) *fakeStripe {
	t.Helper()
	f := &fakeStripe{status: map[string]string{}, amounts: map[string]string{}}
	srv := httptest.NewServer(http.HandlerFunc(f.serve))
	stripe.SetBackend(stripe.APIBackend, stripe.GetBackendWithConfig(stripe.APIBackend, &stripe.BackendConfig{
		URL:               stripe.String(srv.URL),
		MaxNetworkRetries: stripe.Int64(0),
		LeveledLogger:     &stripe.LeveledLogger{Level: stripe.LevelNull},
	}))
	stripe.Key = "sk_test_fake"
	cfg.StripeSecretKey = "sk_test_fake"
	t.Cleanup(func() {
		stripe.SetBackend(stripe.APIBackend, nil)
		stripe.Key = ""
		srv.Close()
	})
	return f
}

func (f *fakeStripe) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	intent := func(id string) map[string]any {
		return map[string]any{"id": id, "object": "payment_intent", "status": f.status[id], "client_secret": id + "_secret"}
	}
	path := strings.TrimPrefix(r.URL.Path, "/v1/")
	var out any
	switch {
	case r.Method == http.MethodPost && path == "payment_intents":
		id := fmt.Sprintf("pi_%d", len(f.status)+1)
		f.status[id] = "requires_payment_method"
		_ = r.ParseForm()
		f.amounts[id] = r.PostForm.Get("amount")
		out = intent(id)
	case r.Method == http.MethodGet && strings.HasPrefix(path, "payment_intents/"):
		out = intent(strings.TrimPrefix(path, "payment_intents/"))
	case r.Method == http.MethodPost && strings.HasSuffix(path, "/cancel"):
		id := strings.TrimSuffix(strings.TrimPrefix(path, "payment_intents/"), "/cancel")
		f.cancels.Add(1)
		f.status[id] = "canceled"
		out = intent(id)
	case r.Method == http.MethodPost && path == "refunds":
		if f.failRefund.Load() > 0 {
			f.failRefund.Add(-1)
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"error":{"type":"api_error","message":"boom"}}`))
			return
		}
		f.refunds.Add(1)
		out = map[string]any{"id": "re_1", "object": "refund", "status": "succeeded"}
	default:
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"error":{"type":"invalid_request_error","message":"not faked"}}`))
		return
	}
	_ = json.NewEncoder(w).Encode(out)
}

// succeed marks every intent as paid, as if the customer finished paying.
func (f *fakeStripe) succeed() {
	f.mu.Lock()
	defer f.mu.Unlock()
	for id := range f.status {
		f.status[id] = "succeeded"
	}
}

type deadlineEnv struct {
	h                  http.Handler
	db                 *gorm.DB
	stripe             *fakeStripe
	cfg                *config.Config
	jobs               *services.OrderService
	customer, washer   string
	vehicleID, address any
}

func newDeadlineEnv(t *testing.T) *deadlineEnv {
	t.Helper()
	h, cfg, db := newTestEnv(t)
	env := &deadlineEnv{h: h, db: db, stripe: newFakeStripe(t, cfg), cfg: cfg}
	catalog := services.NewCatalogService(db)
	env.jobs = services.NewOrderService(db, services.NewPaymentService(db, cfg, catalog), catalog)
	env.customer = accessToken(t, login(t, h, "demo@washhome.com", "123456"))
	env.washer = accessToken(t, login(t, h, "provider@washhome.com", "123456"))
	env.vehicleID = dataArray(t, do(t, h, http.MethodGet, "/api/v1/vehicles", env.customer, nil, http.StatusOK))[0].(map[string]any)["id"]
	env.address = dataArray(t, do(t, h, http.MethodGet, "/api/v1/addresses", env.customer, nil, http.StatusOK))[0].(map[string]any)["id"]
	return env
}

func (e *deadlineEnv) order(t *testing.T, fields map[string]any) map[string]any {
	t.Helper()
	body := map[string]any{"vehicleId": e.vehicleID, "addressId": e.address, "serviceId": "srv-simples", "paymentMethod": "pix"}
	for k, v := range fields {
		body[k] = v
	}
	return dataObject(t, do(t, e.h, http.MethodPost, "/api/v1/orders", e.customer, body, http.StatusCreated))
}

// paidOnDemand creates an on-demand order and pays it through the fake Stripe.
func (e *deadlineEnv) paidOnDemand(t *testing.T) (id string, paidAt time.Time) {
	t.Helper()
	id = e.order(t, map[string]any{"kind": "on_demand"})["id"].(string)
	do(t, e.h, http.MethodPost, "/api/v1/orders/"+id+"/payment-intent", e.customer, map[string]any{}, http.StatusCreated)
	e.stripe.succeed()
	paidAt = time.Now()
	do(t, e.h, http.MethodGet, "/api/v1/orders/"+id+"/payment", e.customer, nil, http.StatusOK) // syncs the intent
	return id, paidAt
}

func (e *deadlineEnv) get(t *testing.T, id string) map[string]any {
	t.Helper()
	return dataObject(t, do(t, e.h, http.MethodGet, "/api/v1/orders/"+id, e.customer, nil, http.StatusOK))
}

func availableIDs(t *testing.T, h http.Handler, token string) map[string]bool {
	t.Helper()
	ids := map[string]bool{}
	for _, o := range dataArray(t, do(t, h, http.MethodGet, "/api/v1/provider/orders/available", token, nil, http.StatusOK)) {
		ids[o.(map[string]any)["id"].(string)] = true
	}
	return ids
}

func TestOnDemandExpiresAfterFiveMinutesWithOneRefund(t *testing.T) {
	e := newDeadlineEnv(t)
	ctx := context.Background()

	// Cash is refused (no new order takes it).
	do(t, e.h, http.MethodPost, "/api/v1/orders", e.customer, map[string]any{
		"vehicleId": e.vehicleID, "addressId": e.address, "serviceId": "srv-simples", "paymentMethod": "cash", "kind": "on_demand",
	}, http.StatusUnprocessableEntity)

	// Not offered to Washers until paid.
	unpaid := e.order(t, map[string]any{"kind": "on_demand"})["id"].(string)
	if availableIDs(t, e.h, e.washer)[unpaid] {
		t.Fatal("unpaid on-demand order offered to Washers")
	}
	do(t, e.h, http.MethodPost, "/api/v1/orders/"+unpaid+"/accept", e.washer, nil, http.StatusConflict)

	id, paidAt := e.paidOnDemand(t)
	if !availableIDs(t, e.h, e.washer)[id] {
		t.Fatal("paid on-demand order not offered to Washers")
	}

	e.jobs.ExpireOverdue(ctx, paidAt.Add(4*time.Minute))
	if s := e.get(t, id)["status"]; s != "requested" {
		t.Fatalf("status after 4 min = %v, want requested", s)
	}

	// Several instances run the job at once after the 5 minutes, then again.
	at := paidAt.Add(services.OnDemandWindow + time.Second)
	parallel(5, func(int) struct{} { e.jobs.ExpireOverdue(ctx, at); return struct{}{} })
	e.jobs.ExpireOverdue(ctx, at.Add(time.Minute))

	o := e.get(t, id)
	if o["status"] != "expired" || o["paymentStatus"] != "refunded" || o["cancellationReason"] != "Nenhum Washer aceitou a tempo." {
		t.Fatalf("got status=%v payment=%v reason=%v", o["status"], o["paymentStatus"], o["cancellationReason"])
	}
	if n := e.stripe.refunds.Load(); n != 1 {
		t.Fatalf("%d refunds, want 1", n)
	}
	do(t, e.h, http.MethodPost, "/api/v1/orders/"+id+"/accept", e.washer, nil, http.StatusConflict)

	// The unpaid one (no payment started) expired too, with nothing to refund.
	if o := e.get(t, unpaid); o["status"] != "expired" || o["cancellationReason"] != "O pagamento não foi concluído a tempo." {
		t.Fatalf("unpaid order: status=%v reason=%v", o["status"], o["cancellationReason"])
	}
}

func TestOnDemandUnpaidIntentIsCancelledNotRefunded(t *testing.T) {
	e := newDeadlineEnv(t)
	id := e.order(t, map[string]any{"kind": "on_demand"})["id"].(string)
	do(t, e.h, http.MethodPost, "/api/v1/orders/"+id+"/payment-intent", e.customer, map[string]any{}, http.StatusCreated)

	e.jobs.ExpireOverdue(context.Background(), time.Now().Add(services.OnDemandWindow+time.Second))
	o := e.get(t, id)
	if o["status"] != "expired" || o["paymentStatus"] != "cancelled" {
		t.Fatalf("got status=%v payment=%v", o["status"], o["paymentStatus"])
	}
	if e.stripe.cancels.Load() != 1 || e.stripe.refunds.Load() != 0 {
		t.Fatalf("cancels=%d refunds=%d, want 1 and 0", e.stripe.cancels.Load(), e.stripe.refunds.Load())
	}
}

func TestOnDemandCustomerCancelRefundsInFull(t *testing.T) {
	e := newDeadlineEnv(t)
	id, _ := e.paidOnDemand(t)
	o := dataObject(t, do(t, e.h, http.MethodPost, "/api/v1/orders/"+id+"/cancel", e.customer, map[string]any{}, http.StatusOK))
	if o["status"] != "cancelled" || o["paymentStatus"] != "refunded" || e.stripe.refunds.Load() != 1 {
		t.Fatalf("got status=%v payment=%v refunds=%d", o["status"], o["paymentStatus"], e.stripe.refunds.Load())
	}
}

func TestOnDemandConcurrentAcceptOneWinnerAndNoExpiry(t *testing.T) {
	e := newDeadlineEnv(t)
	washerB := newWasher(t, e.h, "washer2@example.com", "11988887777")
	id, paidAt := e.paidOnDemand(t)

	tokens := []string{e.washer, washerB}
	got := parallel(10, func(i int) int {
		code, _ := send(e.h, http.MethodPost, "/api/v1/orders/"+id+"/accept", tokens[i%2], nil, nil)
		return code
	})
	winners := map[string]bool{}
	for i, code := range got {
		if code == http.StatusOK {
			winners[tokens[i%2]] = true
		} else if code != http.StatusConflict {
			t.Fatalf("accept %d: status %d", i, code)
		}
	}
	if len(winners) != 1 {
		t.Fatalf("%d Washers got the order, want 1", len(winners))
	}

	e.jobs.ExpireOverdue(context.Background(), paidAt.Add(time.Hour))
	if o := e.get(t, id); o["status"] != "accepted" || e.stripe.refunds.Load() != 0 {
		t.Fatalf("accepted order touched by the job: status=%v refunds=%d", o["status"], e.stripe.refunds.Load())
	}
}

func TestRefundRetriedOnceAfterFailure(t *testing.T) {
	e := newDeadlineEnv(t)
	ctx := context.Background()
	id, paidAt := e.paidOnDemand(t)

	// Stripe fails both refunds of the first run (on closing and on the retry
	// pass): the order still expires, the payment stays paid, a later run refunds.
	e.stripe.failRefund.Store(2)
	e.jobs.ExpireOverdue(ctx, paidAt.Add(6*time.Minute))
	if o := e.get(t, id); o["status"] != "expired" || o["paymentStatus"] != "paid" {
		t.Fatalf("after failed refund: status=%v payment=%v", o["status"], o["paymentStatus"])
	}
	parallel(5, func(int) struct{} { e.jobs.ExpireOverdue(ctx, paidAt.Add(7*time.Minute)); return struct{}{} })
	if o := e.get(t, id); o["paymentStatus"] != "refunded" || e.stripe.refunds.Load() != 1 {
		t.Fatalf("after retry: payment=%v refunds=%d", o["paymentStatus"], e.stripe.refunds.Load())
	}
}

func TestScheduledOrderDeadlineIsStoredAndEnforced(t *testing.T) {
	e := newDeadlineEnv(t)
	loc, _ := time.LoadLocation(services.DefaultTimeZone)
	at := func(days int) string {
		d := time.Now().In(loc).AddDate(0, 0, days)
		for d.Weekday() == time.Sunday {
			d = d.AddDate(0, 0, 1)
			days++
		}
		return time.Date(d.Year(), d.Month(), d.Day(), 10, 0, 0, 0, loc).Format(time.RFC3339)
	}
	respondIn := func(o map[string]any) time.Duration {
		ts, err := time.Parse(time.RFC3339, o["respondBy"].(string))
		if err != nil {
			t.Fatalf("respondBy: %v", err)
		}
		return time.Until(ts).Round(time.Minute)
	}

	far := e.order(t, map[string]any{"scheduledAt": at(4), "timeZone": "America/Sao_Paulo"})
	if d := respondIn(far); d != 24*time.Hour {
		t.Fatalf("4 days ahead: respond in %v, want 24h", d)
	}
	// Tomorrow (or Monday after a Sunday): 1 or 2 days ahead, so 1h. The exact
	// 2/3-day boundary is covered by TestScheduledRespondBy.
	near := e.order(t, map[string]any{"scheduledAt": at(1)})
	if d := respondIn(near); d != time.Hour {
		t.Fatalf("1 day ahead: respond in %v, want 1h", d)
	}
	do(t, e.h, http.MethodPost, "/api/v1/orders", e.customer, map[string]any{
		"vehicleId": e.vehicleID, "addressId": e.address, "serviceId": "srv-simples", "paymentMethod": "pix",
		"scheduledAt": at(4), "timeZone": "Mars/Olympus",
	}, http.StatusUnprocessableEntity)

	e.jobs.ExpireOverdue(context.Background(), time.Now().Add(time.Hour+time.Minute))
	if o := e.get(t, near["id"].(string)); o["status"] != "cancelled" || o["cancellationReason"] != "O Washer não respondeu no prazo." {
		t.Fatalf("near order: status=%v reason=%v", o["status"], o["cancellationReason"])
	}
	if o := e.get(t, far["id"].(string)); o["status"] != "requested" {
		t.Fatalf("far order closed early: %v", o["status"])
	}
	do(t, e.h, http.MethodPost, "/api/v1/orders/"+near["id"].(string)+"/accept", e.washer, nil, http.StatusConflict)
}

func postPhotos(h http.Handler, orderID, token string, photos ...[]byte) (int, map[string]any) {
	return postPhotosWith(h, orderID, token, nil, photos...)
}

func postPhotosWith(h http.Handler, orderID, token string, fields map[string]string, photos ...[]byte) (int, map[string]any) {
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	for k, v := range fields {
		_ = w.WriteField(k, v)
	}
	for i, p := range photos {
		part, _ := w.CreateFormFile("photos", fmt.Sprintf("%d.png", i))
		_, _ = part.Write(p)
	}
	_ = w.Close()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/orders/"+orderID+"/photos", &body)
	req.Header.Set("Content-Type", w.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var out struct {
		Data map[string]any `json:"data"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out.Data
}

func TestServicePhotosAreLimitedAndImmutable(t *testing.T) {
	h, _, db := newTestEnv(t)
	customer := accessToken(t, login(t, h, "demo@washhome.com", "123456"))
	washer := accessToken(t, login(t, h, "provider@washhome.com", "123456"))
	other := accessToken(t, dataObject(t, do(t, h, http.MethodPost, "/api/v1/auth/register", "", map[string]any{
		"name": "Outro Washer", "email": "washer3@example.com", "phone": "11988886666", "password": "secret123", "role": "provider",
	}, http.StatusCreated)))
	id := newWashOrder(t, h, customer, nil).data["id"].(string)

	// Before: customer only, real images only, at most 5 even when sent at once.
	if code, _ := postPhotos(h, id, washer, tinyPNG); code != http.StatusForbidden {
		t.Fatalf("Washer before photo: %d, want 403", code)
	}
	if code, _ := postPhotos(h, id, customer, []byte("not an image")); code != http.StatusUnprocessableEntity {
		t.Fatalf("non-image: %d, want 422", code)
	}
	if code, _ := postPhotos(h, id, customer, tinyPNG, tinyPNG, tinyPNG, tinyPNG, tinyPNG, tinyPNG); code != http.StatusUnprocessableEntity {
		t.Fatalf("6 photos at once: %d, want 422", code)
	}
	parallel(8, func(int) int { code, _ := postPhotos(h, id, customer, tinyPNG); return code })
	var before int64
	db.Model(&models.ServicePhoto{}).Where("order_id = ? AND stage = ?", id, "before").Count(&before)
	if before != 5 {
		t.Fatalf("%d before photos stored, want 5", before)
	}

	// After: the assigned Washer, once washing; the customer can no longer add.
	do(t, h, http.MethodPost, "/api/v1/orders/"+id+"/accept", washer, nil, http.StatusOK)
	if code, _ := postPhotos(h, id, washer, tinyPNG); code != http.StatusConflict {
		t.Fatalf("after photo before washing: %d, want 409", code)
	}
	for range 3 {
		do(t, h, http.MethodPost, "/api/v1/orders/"+id+"/advance", washer, nil, http.StatusOK)
	}
	if code, _ := postPhotos(h, id, customer, tinyPNG); code != http.StatusConflict {
		t.Fatalf("customer photo while washing: %d, want 409", code)
	}
	code, order := postPhotos(h, id, washer, tinyPNG)
	if code != http.StatusCreated {
		t.Fatalf("after photo: %d", code)
	}
	photos := order["photos"].([]any)
	if len(photos) != 6 {
		t.Fatalf("order shows %d photos, want 6", len(photos))
	}
	url := photos[5].(map[string]any)["url"].(string)
	for token, want := range map[string]int{customer: http.StatusOK, washer: http.StatusOK, other: http.StatusNotFound} {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/"+url, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Fatalf("GET photo: %d, want %d", rec.Code, want)
		}
	}

	// No route edits or deletes, and GORM refuses to.
	req := httptest.NewRequest(http.MethodDelete, "/api/v1/"+url, nil)
	req.Header.Set("Authorization", "Bearer "+customer)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound && rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("DELETE photo: %d", rec.Code)
	}
	var p models.ServicePhoto
	db.First(&p, "order_id = ?", id)
	created := p.CreatedAt
	if err := db.Delete(&p).Error; err == nil {
		t.Fatal("delete should fail")
	}
	if err := db.Model(&p).Update("stage", "after").Error; err == nil {
		t.Fatal("update should fail")
	}
	var again models.ServicePhoto
	if err := db.First(&again, "id = ?", p.ID).Error; err != nil || again.Stage != p.Stage || !again.CreatedAt.Equal(created) {
		t.Fatalf("photo changed: %+v (%v)", again, err)
	}
}
