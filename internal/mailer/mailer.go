// Package mailer sends transactional e-mails through Resend's HTTP API.
// SMTP is not used because Railway blocks it on the Hobby plan.
package mailer

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"html/template"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/washhome/api/internal/i18n"
)

const resendURL = "https://api.resend.com/emails"

//go:embed assets/logo.png
var logo []byte

//go:embed assets/reset_code.html
var resetCodeHTML string

var resetCodeTemplate = template.Must(template.New("reset_code").Parse(resetCodeHTML))

// Mailer sends the e-mails of the API.
type Mailer struct {
	apiKey string
	from   string
	url    string
	client *http.Client
}

// New returns a Mailer. from is like `Wash Home <no-reply@example.com>`, on a
// domain verified in Resend.
func New(apiKey, from string) *Mailer {
	return &Mailer{apiKey: apiKey, from: from, url: resendURL, client: &http.Client{Timeout: 15 * time.Second}}
}

type attachment struct {
	Filename    string `json:"filename"`
	Content     []byte `json:"content"` // encoding/json writes it as base64
	ContentType string `json:"content_type"`
	ContentID   string `json:"content_id"`
}

type message struct {
	From        string       `json:"from"`
	To          []string     `json:"to"`
	Subject     string       `json:"subject"`
	HTML        string       `json:"html"`
	Text        string       `json:"text"`
	Attachments []attachment `json:"attachments"`
}

// SendResetCode e-mails the password recovery code.
func (m *Mailer) SendResetCode(ctx context.Context, to, name, code string, ttl time.Duration) error {
	lang := i18n.FromContext(ctx)
	html, text, err := renderResetCode(lang, name, code, ttl)
	if err != nil {
		return err
	}
	return m.send(ctx, message{
		From: m.from, To: []string{to}, Subject: i18n.T(lang, "Seu código para redefinir a senha"), HTML: html, Text: text,
		// Sent inside the e-mail, so it shows even if the website is down.
		Attachments: []attachment{{Filename: "logo.png", Content: logo, ContentType: "image/png", ContentID: "logo"}},
	})
}

func renderResetCode(lang, name, code string, ttl time.Duration) (html, text string, err error) {
	first, _, _ := strings.Cut(strings.TrimSpace(name), " ")
	validity := i18n.T(lang, humanDuration(ttl))
	var buf bytes.Buffer
	if err := resetCodeTemplate.Execute(&buf, map[string]any{"Lang": lang, "T": func(s string) string { return i18n.T(lang, s) }, "Name": first, "Code": code, "Validity": validity}); err != nil {
		return "", "", err
	}
	text = fmt.Sprintf(i18n.T(lang, "Olá, %s!\n\nSeu código para redefinir a senha da Wash Home é: %s\n\n"+
		"Ele vale por %s e só pode ser usado uma vez. Não compartilhe este código com ninguém.\n\n"+
		"Se você não pediu a troca, ignore este e-mail: sua senha continua a mesma.\n"), first, code, validity)
	return buf.String(), text, nil
}

func (m *Mailer) send(ctx context.Context, msg message) error {
	body, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, m.url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+m.apiKey)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "washhome-api")
	res, err := m.client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode >= 300 {
		detail, _ := io.ReadAll(io.LimitReader(res.Body, 500))
		return fmt.Errorf("resend: status %d: %s", res.StatusCode, detail)
	}
	return nil
}

func humanDuration(d time.Duration) string {
	if d >= time.Hour && d%time.Hour == 0 {
		if d == time.Hour {
			return "1 hora"
		}
		return fmt.Sprintf("%d horas", d/time.Hour)
	}
	if m := int(d.Minutes()); m > 1 {
		return fmt.Sprintf("%d minutos", m)
	}
	return "1 minuto"
}
