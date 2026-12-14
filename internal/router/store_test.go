package router_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/washhome/api/internal/models"
)

func listOf(t *testing.T, resp map[string]any) ([]map[string]any, float64) {
	t.Helper()
	raw := dataArray(t, resp)
	out := make([]map[string]any, 0, len(raw))
	for _, r := range raw {
		out = append(out, r.(map[string]any))
	}
	total := resp["meta"].(map[string]any)["total"].(float64)
	return out, total
}

func searchProducts(t *testing.T, h http.Handler, query string) ([]map[string]any, float64) {
	t.Helper()
	return listOf(t, do(t, h, http.MethodGet, "/api/v1/store/products?"+query, "", nil, http.StatusOK))
}

func findBySKU(list []map[string]any, sku string) map[string]any {
	for _, p := range list {
		if p["sku"] == sku {
			return p
		}
	}
	return nil
}

func TestStoreCatalogSearch(t *testing.T) {
	h, _ := newTestServer(t)

	cats := dataArray(t, do(t, h, http.MethodGet, "/api/v1/store/categories", "", nil, http.StatusOK))
	if len(cats) != 7 {
		t.Fatalf("categories = %d, want 7 roots", len(cats))
	}

	all, total := searchProducts(t, h, "pageSize=60")
	if total != 19 {
		t.Fatalf("published products = %v, want 19 (drafts and products in review stay hidden)", total)
	}
	if all[0]["sponsored"] != true {
		t.Fatalf("default sort should rank sponsored products first, got %v", all[0]["name"])
	}
	if findBySKU(all, "AB-CE-001") != nil || findBySKU(all, "AB-IN-001") != nil {
		t.Fatal("draft or pending product is public")
	}

	if _, n := searchProducts(t, h, "q=microfibra"); n != 1 {
		t.Fatalf("search by name: %v results, want 1", n)
	}
	if _, n := searchProducts(t, h, "q=wh-la-001"); n != 1 {
		t.Fatalf("search by SKU: %v results, want 1", n)
	}
	if _, n := searchProducts(t, h, "category=equipamentos"); n != 3 {
		t.Fatalf("category with subcategories: %v results, want 3", n)
	}
	if _, n := searchProducts(t, h, "category=politrizes&inStock=true"); n != 0 {
		t.Fatalf("out-of-stock filter: %v results, want 0", n)
	}
	if _, n := searchProducts(t, h, "brand=Torque,Microtex"); n != 6 {
		t.Fatalf("brand filter: %v results, want 6", n)
	}
	if _, n := searchProducts(t, h, "minPrice=100000"); n != 1 {
		t.Fatalf("price filter: %v results, want 1", n)
	}
	cheap, _ := searchProducts(t, h, "sort=price_asc&pageSize=3")
	if cheap[0]["priceCents"].(float64) > cheap[1]["priceCents"].(float64) {
		t.Fatal("price_asc is not ascending")
	}
	page2, _ := searchProducts(t, h, "sort=price_asc&pageSize=3&page=2")
	if page2[0]["priceCents"].(float64) < cheap[2]["priceCents"].(float64) {
		t.Fatal("page 2 starts before page 1 ends")
	}

	facets := dataObject(t, do(t, h, http.MethodGet, "/api/v1/store/products/facets?category=limpeza", "", nil, http.StatusOK))
	if len(facets["brands"].([]any)) == 0 || facets["maxPriceCents"].(float64) <= facets["minPriceCents"].(float64) {
		t.Fatalf("facets = %v", facets)
	}

	detail := dataObject(t, do(t, h, http.MethodGet, "/api/v1/store/products/"+all[0]["slug"].(string), "", nil, http.StatusOK))
	if detail["product"].(map[string]any)["seller"].(map[string]any)["name"] == "" {
		t.Fatal("product detail without seller")
	}
}

func uploadProductImage(t *testing.T, h http.Handler, base, id, token string) map[string]any {
	t.Helper()
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	part, _ := w.CreateFormFile("images", "produto.png")
	_, _ = part.Write(tinyPNG)
	_ = w.Close()
	req := httptest.NewRequest(http.MethodPost, base+"/products/"+id+"/images", &body)
	req.Header.Set("Content-Type", w.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("upload image: status %d; body=%s", rec.Code, rec.Body.String())
	}
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return dataObject(t, out)
}

func TestStoreSponsorPanelIsolationAndApproval(t *testing.T) {
	h, _ := newTestServer(t)
	sponsor := accessToken(t, login(t, h, "sponsor@washhome.com", "123456"))
	admin := accessToken(t, login(t, h, "admin@washhome.com", "123456"))
	customer := accessToken(t, login(t, h, "demo@washhome.com", "123456"))

	// Roles: customers can't open the panels; sponsors can't buy.
	do(t, h, http.MethodGet, "/api/v1/sponsor/products", customer, nil, http.StatusForbidden)
	do(t, h, http.MethodGet, "/api/v1/admin/store/products", customer, nil, http.StatusForbidden)
	do(t, h, http.MethodGet, "/api/v1/admin/store/products", sponsor, nil, http.StatusForbidden)
	do(t, h, http.MethodGet, "/api/v1/store/cart", sponsor, nil, http.StatusForbidden)

	me := dataObject(t, do(t, h, http.MethodGet, "/api/v1/sponsor/me", sponsor, nil, http.StatusOK))
	if me["name"] != "AutoBrilho Distribuidora" {
		t.Fatalf("sponsor seller = %v", me["name"])
	}

	own, total := listOf(t, do(t, h, http.MethodGet, "/api/v1/sponsor/products?pageSize=60", sponsor, nil, http.StatusOK))
	if total != 5 {
		t.Fatalf("sponsor sees %v products, want only its 5", total)
	}
	for _, p := range own {
		if p["seller"].(map[string]any)["id"] != "seller-demo-autobrilho" {
			t.Fatalf("sponsor listed another seller's product: %v", p["name"])
		}
	}

	// Another seller's product does not exist for the sponsor.
	others, _ := listOf(t, do(t, h, http.MethodGet, "/api/v1/admin/store/products?sellerId="+models.PlatformSellerID+"&pageSize=1", admin, nil, http.StatusOK))
	foreign := others[0]["id"].(string)
	do(t, h, http.MethodGet, "/api/v1/sponsor/products/"+foreign, sponsor, nil, http.StatusNotFound)
	do(t, h, http.MethodPatch, "/api/v1/sponsor/products/"+foreign, sponsor, map[string]any{"priceCents": 1}, http.StatusNotFound)
	do(t, h, http.MethodPost, "/api/v1/sponsor/products/"+foreign+"/status", sponsor, map[string]any{"status": "inactive"}, http.StatusNotFound)
	do(t, h, http.MethodDelete, "/api/v1/sponsor/products/"+foreign, sponsor, nil, http.StatusNotFound)

	// A sponsor's new product is a draft and can't be featured or moved to
	// another seller by the sponsor.
	cats := dataArray(t, do(t, h, http.MethodGet, "/api/v1/store/categories", "", nil, http.StatusOK))
	categoryID := cats[0].(map[string]any)["id"].(string)
	created := dataObject(t, do(t, h, http.MethodPost, "/api/v1/sponsor/products", sponsor, map[string]any{
		"name": "Pretinho para pneus 1 L", "sku": "AB-PN-001", "categoryId": categoryID, "priceCents": 3990,
		"stock": 10, "featured": true, "sponsored": true, "sellerId": models.PlatformSellerID,
		"specs": []map[string]string{{"label": "Volume", "value": "1 L"}},
	}, http.StatusCreated))
	id := created["id"].(string)
	if created["status"] != "draft" || created["featured"] == true || created["sponsored"] == true ||
		created["seller"].(map[string]any)["id"] != "seller-demo-autobrilho" {
		t.Fatalf("sponsor product = %v", created)
	}
	do(t, h, http.MethodPost, "/api/v1/sponsor/products", sponsor, map[string]any{
		"name": "Outro com o mesmo código", "sku": "AB-PN-001", "categoryId": categoryID, "priceCents": 100,
	}, http.StatusConflict)

	withImage := uploadProductImage(t, h, "/api/v1/sponsor", id, sponsor)
	images := withImage["images"].([]any)
	if len(images) != 1 {
		t.Fatalf("images = %v", images)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/"+images[0].(string), nil))
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "image/png" {
		t.Fatalf("product image: status %d", rec.Code)
	}

	// Approval: the sponsor can't publish before Wash Home approves it.
	do(t, h, http.MethodPost, "/api/v1/sponsor/products/"+id+"/status", sponsor, map[string]any{"status": "published"}, http.StatusForbidden)
	do(t, h, http.MethodPost, "/api/v1/sponsor/products/"+id+"/status", sponsor, map[string]any{"status": "pending_review"}, http.StatusOK)
	if _, n := searchProducts(t, h, "q=pretinho"); n != 0 {
		t.Fatal("product in review is public")
	}
	review, _ := listOf(t, do(t, h, http.MethodGet, "/api/v1/admin/store/products?status=pending_review", admin, nil, http.StatusOK))
	if findBySKU(review, "AB-PN-001") == nil {
		t.Fatal("admin review queue misses the sponsor's product")
	}
	do(t, h, http.MethodPost, "/api/v1/admin/store/products/"+id+"/status", admin, map[string]any{"status": "published"}, http.StatusOK)
	if _, n := searchProducts(t, h, "q=pretinho"); n != 1 {
		t.Fatal("approved product is not public")
	}
	// Once approved, the sponsor turns it off and on by itself.
	do(t, h, http.MethodPost, "/api/v1/sponsor/products/"+id+"/status", sponsor, map[string]any{"status": "inactive"}, http.StatusOK)
	do(t, h, http.MethodPost, "/api/v1/sponsor/products/"+id+"/status", sponsor, map[string]any{"status": "published"}, http.StatusOK)

	do(t, h, http.MethodPatch, "/api/v1/sponsor/products/"+id, sponsor, map[string]any{"priceCents": 3490, "stock": 7}, http.StatusOK)
	history := dataArray(t, do(t, h, http.MethodGet, "/api/v1/sponsor/products/"+id+"/history", sponsor, nil, http.StatusOK))
	if len(history) < 6 {
		t.Fatalf("history has %d entries, want create, image, 4 status changes and the update", len(history))
	}

	// A suspended sponsor loses access to its panel.
	do(t, h, http.MethodPatch, "/api/v1/admin/store/sellers/seller-demo-autobrilho", admin, map[string]any{"status": "suspended"}, http.StatusOK)
	do(t, h, http.MethodGet, "/api/v1/sponsor/products", sponsor, nil, http.StatusForbidden)
	if _, n := searchProducts(t, h, "q=pretinho"); n != 0 {
		t.Fatal("a suspended seller's products are still public")
	}
}

func cartAdd(t *testing.T, h http.Handler, token, productID string, qty int, want int) map[string]any {
	t.Helper()
	return do(t, h, http.MethodPut, "/api/v1/store/cart/items/"+productID, token, map[string]any{"quantity": qty}, want)
}

func productStock(t *testing.T, h http.Handler, slug string) float64 {
	t.Helper()
	d := dataObject(t, do(t, h, http.MethodGet, "/api/v1/store/products/"+url.PathEscape(slug), "", nil, http.StatusOK))
	return d["product"].(map[string]any)["stock"].(float64)
}

func TestStoreCheckoutAndSellerDeliveries(t *testing.T) {
	h, _, db := newTestEnv(t)
	customer := accessToken(t, login(t, h, "demo@washhome.com", "123456"))
	washer := accessToken(t, login(t, h, "provider@washhome.com", "123456"))
	sponsor := accessToken(t, login(t, h, "sponsor@washhome.com", "123456"))
	admin := accessToken(t, login(t, h, "admin@washhome.com", "123456"))

	all, _ := searchProducts(t, h, "pageSize=60")
	sponsored := findBySKU(all, "AB-VT-001") // AutoBrilho, 12% commission
	platform := findBySKU(all, "WH-MI-001")
	sponsoredStock := productStock(t, h, sponsored["slug"].(string))

	// Washers buy too.
	cartAdd(t, h, washer, platform["id"].(string), 1, http.StatusOK)

	cartAdd(t, h, customer, sponsored["id"].(string), 9999, http.StatusUnprocessableEntity)
	cartAdd(t, h, customer, sponsored["id"].(string), 2, http.StatusOK)
	cart := dataObject(t, cartAdd(t, h, customer, platform["id"].(string), 1, http.StatusOK))
	wantSubtotal := 2*sponsored["priceCents"].(float64) + platform["priceCents"].(float64)
	if cart["subtotalCents"].(float64) != wantSubtotal || cart["canCheckout"] != true {
		t.Fatalf("cart = %v", cart)
	}

	addresses := dataArray(t, do(t, h, http.MethodGet, "/api/v1/addresses", customer, nil, http.StatusOK))
	addressID := addresses[0].(map[string]any)["id"]
	out := dataObject(t, do(t, h, http.MethodPost, "/api/v1/store/checkout", customer, map[string]any{
		"addressId": addressID, "paymentMethod": "creditCard",
	}, http.StatusCreated))
	order := out["order"].(map[string]any)
	orderID := order["id"].(string)
	if order["status"] != "pending_payment" || order["totalCents"].(float64) != wantSubtotal || len(order["sellerOrders"].([]any)) != 2 {
		t.Fatalf("order = %v", order)
	}
	if got := productStock(t, h, sponsored["slug"].(string)); got != sponsoredStock-2 {
		t.Fatalf("stock after checkout = %v, want %v", got, sponsoredStock-2)
	}
	if items := dataObject(t, do(t, h, http.MethodGet, "/api/v1/store/cart", customer, nil, http.StatusOK))["items"].([]any); len(items) != 0 {
		t.Fatal("cart not emptied after checkout")
	}

	// Unpaid orders aren't sales yet.
	if _, n := listOf(t, do(t, h, http.MethodGet, "/api/v1/sponsor/deliveries", sponsor, nil, http.StatusOK)); n != 0 {
		t.Fatalf("sponsor sees %v unpaid deliveries", n)
	}

	// Stripe confirms the payment (simulated: there is no Stripe in tests).
	if err := db.Model(&models.StoreOrder{}).Where("id = ?", orderID).
		Updates(map[string]any{"status": models.StoreOrderPaid, "payment_status": models.PaymentPaid, "paid_at": time.Now()}).Error; err != nil {
		t.Fatal(err)
	}

	mine, n := listOf(t, do(t, h, http.MethodGet, "/api/v1/sponsor/deliveries", sponsor, nil, http.StatusOK))
	if n != 1 {
		t.Fatalf("sponsor deliveries = %v, want only its own part", n)
	}
	delivery := mine[0]
	subtotal := 2 * sponsored["priceCents"].(float64)
	if delivery["subtotalCents"].(float64) != subtotal || delivery["commissionCents"].(float64) != float64(int64(subtotal*0.12+0.5)) {
		t.Fatalf("sponsor delivery = %v", delivery)
	}
	for _, it := range delivery["items"].([]any) {
		if it.(map[string]any)["productId"] != sponsored["id"] {
			t.Fatal("sponsor delivery shows another seller's item")
		}
	}

	stats := dataObject(t, do(t, h, http.MethodGet, "/api/v1/sponsor/stats", sponsor, nil, http.StatusOK))
	if stats["revenueCents"].(float64) != subtotal || stats["itemsSold"].(float64) != 2 {
		t.Fatalf("sponsor stats = %v", stats)
	}

	// The platform's part of the same order is invisible to the sponsor.
	full := dataObject(t, do(t, h, http.MethodGet, "/api/v1/admin/store/orders/"+orderID, admin, nil, http.StatusOK))
	var platformPart string
	for _, so := range full["sellerOrders"].([]any) {
		if so.(map[string]any)["seller"].(map[string]any)["id"] == models.PlatformSellerID {
			platformPart = so.(map[string]any)["id"].(string)
		}
	}
	do(t, h, http.MethodGet, "/api/v1/sponsor/deliveries/"+platformPart, sponsor, nil, http.StatusNotFound)
	do(t, h, http.MethodPost, "/api/v1/sponsor/deliveries/"+platformPart+"/status", sponsor, map[string]any{"status": "shipped"}, http.StatusNotFound)

	// Fulfillment: forward only; cancelling is for admins.
	do(t, h, http.MethodPost, "/api/v1/sponsor/deliveries/"+delivery["id"].(string)+"/status", sponsor, map[string]any{"status": "cancelled"}, http.StatusForbidden)
	shipped := dataObject(t, do(t, h, http.MethodPost, "/api/v1/sponsor/deliveries/"+delivery["id"].(string)+"/status", sponsor,
		map[string]any{"status": "shipped", "trackingCode": "BR123456789"}, http.StatusOK))
	if shipped["trackingCode"] != "BR123456789" {
		t.Fatalf("delivery = %v", shipped)
	}
	do(t, h, http.MethodPost, "/api/v1/sponsor/deliveries/"+delivery["id"].(string)+"/status", sponsor, map[string]any{"status": "processing"}, http.StatusConflict)
	do(t, h, http.MethodPost, "/api/v1/sponsor/deliveries/"+delivery["id"].(string)+"/status", sponsor, map[string]any{"status": "delivered"}, http.StatusOK)
	do(t, h, http.MethodPost, "/api/v1/admin/store/deliveries/"+platformPart+"/status", admin, map[string]any{"status": "delivered"}, http.StatusOK)

	done := dataObject(t, do(t, h, http.MethodGet, "/api/v1/store/orders/"+orderID, customer, nil, http.StatusOK))
	if done["status"] != "completed" {
		t.Fatalf("order after all deliveries = %v, want completed", done["status"])
	}

	// Cancelling an unpaid order returns its stock.
	before := productStock(t, h, sponsored["slug"].(string))
	cartAdd(t, h, customer, sponsored["id"].(string), 3, http.StatusOK)
	second := dataObject(t, do(t, h, http.MethodPost, "/api/v1/store/checkout", customer, map[string]any{
		"addressId": addressID, "paymentMethod": "pix",
	}, http.StatusCreated))["order"].(map[string]any)
	if got := productStock(t, h, sponsored["slug"].(string)); got != before-3 {
		t.Fatalf("stock reserved = %v, want %v", got, before-3)
	}
	cancelled := dataObject(t, do(t, h, http.MethodPost, fmt.Sprintf("/api/v1/store/orders/%s/cancel", second["id"]), customer, nil, http.StatusOK))
	if cancelled["status"] != "cancelled" {
		t.Fatalf("cancelled order = %v", cancelled["status"])
	}
	if got := productStock(t, h, sponsored["slug"].(string)); got != before {
		t.Fatalf("stock after cancel = %v, want %v", got, before)
	}
	// Other buyers can't see the order.
	do(t, h, http.MethodGet, "/api/v1/store/orders/"+orderID, washer, nil, http.StatusNotFound)
}
