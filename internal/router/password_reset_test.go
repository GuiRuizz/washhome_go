package router_test

import (
	"net/http"
	"testing"
	"time"

	"github.com/washhome/api/internal/models"
)

func forgot(t *testing.T, h http.Handler, email string) string {
	t.Helper()
	data := dataObject(t, do(t, h, http.MethodPost, "/api/v1/auth/forgot-password", "", map[string]any{"email": email}, http.StatusOK))
	code, _ := data["resetCode"].(string)
	return code
}

func reset(t *testing.T, h http.Handler, email, code, password string, want int) {
	t.Helper()
	do(t, h, http.MethodPost, "/api/v1/auth/reset-password", "", map[string]any{"email": email, "code": code, "newPassword": password}, want)
}

func otherCode(code string) string {
	if code == "000000" {
		return "000001"
	}
	return "000000"
}

func TestPasswordResetCode(t *testing.T) {
	const email = "demo@washhome.com"
	h, _, db := newTestEnv(t)
	age := func(d time.Duration) { // makes the codes sent so far d older
		t.Helper()
		var tokens []models.PasswordResetToken
		db.Find(&tokens)
		for _, tk := range tokens {
			if err := db.Model(&tk).Update("created_at", tk.CreatedAt.Add(-d).UTC()).Error; err != nil {
				t.Fatal(err)
			}
		}
	}

	if code := forgot(t, h, "nobody@example.com"); code != "" {
		t.Fatal("code created for an unknown e-mail")
	}
	reset(t, h, "nobody@example.com", "123456", "newsecret", http.StatusBadRequest)

	first := forgot(t, h, email)
	if len(first) != 6 {
		t.Fatalf("code = %q", first)
	}
	if forgot(t, h, email) != "" {
		t.Fatal("second code within the cooldown")
	}
	// Someone else's code doesn't work.
	reset(t, h, "provider@washhome.com", first, "newsecret", http.StatusBadRequest)

	// Five wrong guesses kill the code, even if the sixth is right.
	for range 5 {
		reset(t, h, email, otherCode(first), "newsecret", http.StatusBadRequest)
	}
	reset(t, h, email, first, "newsecret", http.StatusBadRequest)

	// An expired code doesn't work.
	age(2 * time.Minute)
	expired := forgot(t, h, email)
	db.Model(&models.PasswordResetToken{}).Where("used_at IS NULL").Update("expires_at", time.Now().Add(-time.Second).UTC())
	reset(t, h, email, expired, "newsecret", http.StatusBadRequest)

	// Only the latest code works, only once.
	age(2 * time.Minute)
	old := forgot(t, h, email)
	age(2 * time.Minute)
	latest := forgot(t, h, email)
	if old != latest {
		reset(t, h, email, old, "newsecret", http.StatusBadRequest)
	}
	reset(t, h, email, latest, "newsecret", http.StatusOK)
	reset(t, h, email, latest, "othersecret", http.StatusBadRequest)
	login(t, h, email, "newsecret")

	// At most five codes an hour.
	age(2 * time.Minute)
	if forgot(t, h, email) == "" {
		t.Fatal("the fifth code should be created")
	}
	age(2 * time.Minute)
	if forgot(t, h, email) != "" {
		t.Fatal("sixth code in an hour")
	}
}
