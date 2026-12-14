package services

import (
	"context"
	"net/mail"
	"strings"

	"github.com/google/uuid"
	"github.com/washhome/api/internal/httpx"
	"github.com/washhome/api/internal/models"
)

// NormalizePixKey validates a Pix key of the given type and returns it in the
// format the Pix directory (DICT) uses: digits for CPF/CNPJ, lowercase e-mail,
// +55DDNNNNNNNNN phone, lowercase UUID for random keys.
func NormalizePixKey(kind models.PixKeyType, key string) (string, error) {
	key = strings.TrimSpace(key)
	invalid := func(what string) (string, error) {
		return "", httpx.ValidationError(what + " inválido para chave Pix")
	}
	switch kind {
	case models.PixKeyCPF:
		d := nonDigits.ReplaceAllString(key, "")
		if !validCPF(d) {
			return invalid("CPF")
		}
		return d, nil
	case models.PixKeyCNPJ:
		d := nonDigits.ReplaceAllString(key, "")
		if !validCNPJ(d) {
			return invalid("CNPJ")
		}
		return d, nil
	case models.PixKeyEmail:
		addr, err := mail.ParseAddress(key)
		if err != nil || addr.Address != key || len(key) > 77 {
			return invalid("e-mail")
		}
		return strings.ToLower(key), nil
	case models.PixKeyPhone:
		d := nonDigits.ReplaceAllString(key, "")
		if strings.HasPrefix(d, "55") && (len(d) == 12 || len(d) == 13) {
			d = d[2:]
		}
		// DDD (11-99) + 8 digits (landline) or 9 starting with 9 (mobile).
		if len(d) < 10 || len(d) > 11 || d[0] == '0' || d[1] == '0' || (len(d) == 11 && d[2] != '9') {
			return invalid("telefone")
		}
		return "+55" + d, nil
	case models.PixKeyRandom:
		id, err := uuid.Parse(key)
		if err != nil || len(key) != 36 {
			return invalid("chave aleatória")
		}
		return id.String(), nil
	}
	return "", httpx.ValidationError("tipo de chave Pix inválido")
}

func validCPF(d string) bool {
	if len(d) != 11 || strings.Count(d, d[:1]) == 11 {
		return false
	}
	return checkDigit(d[:9], []int{10, 9, 8, 7, 6, 5, 4, 3, 2}) == d[9] &&
		checkDigit(d[:10], []int{11, 10, 9, 8, 7, 6, 5, 4, 3, 2}) == d[10]
}

func validCNPJ(d string) bool {
	if len(d) != 14 || strings.Count(d, d[:1]) == 14 {
		return false
	}
	return checkDigit(d[:12], []int{5, 4, 3, 2, 9, 8, 7, 6, 5, 4, 3, 2}) == d[12] &&
		checkDigit(d[:13], []int{6, 5, 4, 3, 2, 9, 8, 7, 6, 5, 4, 3, 2}) == d[13]
}

// checkDigit is the mod-11 verifier digit used by CPF and CNPJ.
func checkDigit(digits string, weights []int) byte {
	sum := 0
	for i, w := range weights {
		sum += int(digits[i]-'0') * w
	}
	if r := sum % 11; r >= 2 {
		return byte('0' + 11 - r)
	}
	return '0'
}

// MaskPixKey hides most of a key for logs and the change history.
func MaskPixKey(key string) string {
	if key == "" {
		return ""
	}
	r := []rune(key)
	if len(r) <= 4 {
		return strings.Repeat("•", len(r))
	}
	return strings.Repeat("•", len(r)-4) + string(r[len(r)-4:])
}

// PixSender sends a payout's NetCents to its Pix key. Sent=false with no error
// means the transfer is not done yet (manual mode, or the provider confirms
// later); MarkPayoutSent/MarkPayoutFailed settle it then.
type PixSender interface {
	Send(ctx context.Context, payout models.WalletPayout) (sent bool, ref string, err error)
}

// ManualPix leaves every payout pending for an admin to pay in the bank and
// mark as sent or failed.
// shortcut: no Pix API yet (Stripe has no Pix payouts); swap for a provider adapter when one is chosen.
type ManualPix struct{}

func (ManualPix) Send(context.Context, models.WalletPayout) (bool, string, error) {
	return false, "", nil
}
