package services

import (
	"testing"
	"time"

	"github.com/washhome/api/internal/models"
)

func TestNormalizePixKey(t *testing.T) {
	cases := []struct {
		kind     models.PixKeyType
		in, want string // want "" = invalid
	}{
		{models.PixKeyCPF, "529.982.247-25", "52998224725"},
		{models.PixKeyCPF, "529.982.247-24", ""}, // wrong check digit
		{models.PixKeyCPF, "111.111.111-11", ""}, // repeated digits
		{models.PixKeyCPF, "5299822472", ""},
		{models.PixKeyCNPJ, "11.222.333/0001-81", "11222333000181"},
		{models.PixKeyCNPJ, "11.222.333/0001-80", ""},
		{models.PixKeyEmail, "Joao.Silva@Example.com", "joao.silva@example.com"},
		{models.PixKeyEmail, "joao@", ""},
		{models.PixKeyEmail, "João <joao@example.com>", ""},
		{models.PixKeyPhone, "(11) 98765-4321", "+5511987654321"},
		{models.PixKeyPhone, "+55 11 98765-4321", "+5511987654321"},
		{models.PixKeyPhone, "11 3456-7890", "+551134567890"},
		{models.PixKeyPhone, "11 88765-4321", ""}, // 9 digits must start with 9
		{models.PixKeyPhone, "01 98765-4321", ""}, // no DDD 01
		{models.PixKeyRandom, "123E4567-E89B-12D3-A456-426614174000", "123e4567-e89b-12d3-a456-426614174000"},
		{models.PixKeyRandom, "123e4567e89b12d3a456426614174000", ""},
		{"iban", "x", ""},
	}
	for _, c := range cases {
		got, err := NormalizePixKey(c.kind, c.in)
		if c.want == "" && err == nil {
			t.Errorf("%s %q: accepted as %q", c.kind, c.in, got)
		}
		if c.want != "" && (err != nil || got != c.want) {
			t.Errorf("%s %q: got %q, %v; want %q", c.kind, c.in, got, err, c.want)
		}
	}
}

// The payout week runs Wednesday 00:00 to Tuesday 23:59:59, Brasília time,
// whatever the server's zone.
func TestWeekStart(t *testing.T) {
	brt := mustLoadLocation("America/Sao_Paulo")
	wed := time.Date(2026, 12, 9, 0, 0, 0, 0, brt)
	for _, c := range []struct {
		at   time.Time
		want time.Time
	}{
		{wed, wed},
		{wed.Add(-time.Second), wed.AddDate(0, 0, -7)},                         // Tuesday 23:59:59: last week
		{wed.AddDate(0, 0, 6).Add(23 * time.Hour), wed},                        // next Tuesday 23:00
		{wed.AddDate(0, 0, 7), wed.AddDate(0, 0, 7)},                           // next Wednesday 00:00
		{time.Date(2026, 12, 9, 2, 30, 0, 0, time.UTC), wed.AddDate(0, 0, -7)}, // still Tuesday in Brasília
	} {
		if got := WeekStart(c.at); !got.Equal(c.want) {
			t.Errorf("WeekStart(%s) = %s, want %s", c.at, got, c.want)
		}
	}
}
