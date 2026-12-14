package router_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

// send is do() for goroutines: no t.Fatal, just the status and the data object.
func send(h http.Handler, method, path, token string, body any, header map[string]string) (int, map[string]any) {
	raw, _ := json.Marshal(body)
	req := httptest.NewRequest(method, path, bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	for k, v := range header {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var out struct {
		Data map[string]any `json:"data"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out.Data
}

// parallel runs fn n times at once and returns the results in call order.
func parallel[T any](n int, fn func(i int) T) []T {
	out := make([]T, n)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			out[i] = fn(i)
		}()
	}
	close(start)
	wg.Wait()
	return out
}

type result struct {
	code int
	data map[string]any
}

func newWashOrder(t *testing.T, h http.Handler, token string, header map[string]string) result {
	t.Helper()
	vehicles := dataArray(t, do(t, h, http.MethodGet, "/api/v1/vehicles", token, nil, http.StatusOK))
	addresses := dataArray(t, do(t, h, http.MethodGet, "/api/v1/addresses", token, nil, http.StatusOK))
	code, data := send(h, http.MethodPost, "/api/v1/orders", token, map[string]any{
		"vehicleId":     vehicles[0].(map[string]any)["id"],
		"addressId":     addresses[0].(map[string]any)["id"],
		"serviceId":     "srv-completa",
		"scheduledAt":   nextValidSchedule(),
		"paymentMethod": "cash",
	}, header)
	return result{code, data}
}

func TestConcurrentAcceptOnlyOneWasherWins(t *testing.T) {
	h, _ := newTestServer(t)
	customer := accessToken(t, login(t, h, "demo@washhome.com", "123456"))
	washerA := accessToken(t, login(t, h, "provider@washhome.com", "123456"))
	washerB := accessToken(t, dataObject(t, do(t, h, http.MethodPost, "/api/v1/auth/register", "", map[string]any{
		"name": "Outro Washer", "email": "washer2@example.com", "phone": "11988887777", "password": "secret123", "role": "provider",
	}, http.StatusCreated)))

	order := newWashOrder(t, h, customer, nil)
	if order.code != http.StatusCreated {
		t.Fatalf("create order: %d", order.code)
	}
	id := order.data["id"].(string)

	// Both Washers tap "accept" several times at the same moment.
	tokens := []string{washerA, washerB}
	got := parallel(10, func(i int) result {
		code, data := send(h, http.MethodPost, "/api/v1/orders/"+id+"/accept", tokens[i%2], nil, nil)
		return result{code, data}
	})

	final := dataObject(t, do(t, h, http.MethodGet, "/api/v1/orders/"+id, customer, nil, http.StatusOK))
	washer, _ := final["washer"].(map[string]any)
	if washer == nil || final["status"] != "accepted" {
		t.Fatalf("order should be accepted by one Washer: %v", final)
	}
	for i, r := range got {
		won := r.code == http.StatusOK
		if won && r.data["washer"].(map[string]any)["id"] != washer["id"] {
			t.Fatalf("call %d: 200 for the Washer who lost", i)
		}
		if !won && r.code != http.StatusConflict {
			t.Fatalf("call %d: status %d, want 200 or 409", i, r.code)
		}
	}
}

func TestOrderCreateIsIdempotent(t *testing.T) {
	h, _, db := newTestEnv(t)
	customer := accessToken(t, login(t, h, "demo@washhome.com", "123456"))
	key := map[string]string{"Idempotency-Key": "booking-7f1c2a"}

	// A double submit and a network retry: one order, the same answer each time.
	got := parallel(5, func(int) result { return newWashOrder(t, h, customer, key) })
	got = append(got, newWashOrder(t, h, customer, key))
	for i, r := range got {
		if r.code != http.StatusCreated || r.data["id"] != got[0].data["id"] {
			t.Fatalf("call %d: %d %v, want 201 with order %v", i, r.code, r.data["id"], got[0].data["id"])
		}
	}
	var count int64
	db.Table("orders").Where("idempotency_key = ?", "booking-7f1c2a").Count(&count)
	if count != 1 {
		t.Fatalf("%d orders for one key, want 1", count)
	}

	// Without a key each request is a new order, as before.
	if a, b := newWashOrder(t, h, customer, nil), newWashOrder(t, h, customer, nil); a.data["id"] == b.data["id"] {
		t.Fatal("orders without a key should be distinct")
	}
}

func TestStoreCheckoutAndCancelRunOnce(t *testing.T) {
	h, _ := newTestServer(t)
	buyer := accessToken(t, login(t, h, "demo@washhome.com", "123456"))
	addresses := dataArray(t, do(t, h, http.MethodGet, "/api/v1/addresses", buyer, nil, http.StatusOK))
	addressID := addresses[0].(map[string]any)["id"]
	list, _ := searchProducts(t, h, "q=WH-MI-001")
	product := list[0]
	slug, id := product["slug"].(string), product["id"].(string)
	stock := productStock(t, h, slug)

	checkout := func(key string) result {
		header := map[string]string{}
		if key != "" {
			header["Idempotency-Key"] = key
		}
		code, data := send(h, http.MethodPost, "/api/v1/store/checkout", buyer, map[string]any{
			"addressId": addressID, "paymentMethod": "pix",
		}, header)
		return result{code, data}
	}

	// Same key sent five times at once: one order, stock reserved once.
	cartAdd(t, h, buyer, id, 2, http.StatusOK)
	got := parallel(5, func(int) result { return checkout("checkout-1") })
	orderID := ""
	for i, r := range got {
		if r.code != http.StatusCreated {
			t.Fatalf("call %d: status %d, want 201", i, r.code)
		}
		o := r.data["order"].(map[string]any)["id"].(string)
		if orderID == "" {
			orderID = o
		}
		if o != orderID {
			t.Fatalf("call %d returned order %s, want %s", i, o, orderID)
		}
	}
	if s := productStock(t, h, slug); s != stock-2 {
		t.Fatalf("stock %v, want %v", s, stock-2)
	}

	// No key: the cart can still be checked out only once.
	cartAdd(t, h, buyer, id, 1, http.StatusOK)
	created := 0
	for _, r := range parallel(5, func(int) result { return checkout("") }) {
		switch r.code {
		case http.StatusCreated:
			created++
		case http.StatusConflict, http.StatusUnprocessableEntity:
		default:
			t.Fatalf("status %d", r.code)
		}
	}
	if created != 1 || productStock(t, h, slug) != stock-3 {
		t.Fatalf("%d checkouts went through, stock %v; want 1 and %v", created, productStock(t, h, slug), stock-3)
	}

	// Cancelling five times at once returns the stock once.
	for i, r := range parallel(5, func(int) result {
		code, data := send(h, http.MethodPost, "/api/v1/store/orders/"+orderID+"/cancel", buyer, nil, nil)
		return result{code, data}
	}) {
		if r.code != http.StatusOK || r.data["status"] != "cancelled" {
			t.Fatalf("cancel %d: %d %v", i, r.code, r.data["status"])
		}
	}
	if s := productStock(t, h, slug); s != stock-1 {
		t.Fatalf("stock after cancel %v, want %v", s, stock-1)
	}
}
