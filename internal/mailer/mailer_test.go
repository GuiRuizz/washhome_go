package mailer

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/washhome/api/internal/i18n"
)

func TestSendResetCode(t *testing.T) {
	var got message
	status := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer key" {
			t.Errorf("authorization = %q", r.Header.Get("Authorization"))
		}
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Error(err)
		}
		w.WriteHeader(status)
	}))
	defer srv.Close()
	m := New("key", "Wash Home <no-reply@example.com>")
	m.url = srv.URL

	if err := m.SendResetCode(t.Context(), "ana@example.com", "<b>Ana</b> Silva", "012345", 15*time.Minute); err != nil {
		t.Fatal(err)
	}
	if got.To[0] != "ana@example.com" || !strings.Contains(got.Text, "012345") {
		t.Errorf("unexpected message: to %v, text %q", got.To, got.Text)
	}
	for _, want := range []string{"012345", "15 minutos", `src="cid:logo"`, "&lt;b&gt;Ana"} {
		if !strings.Contains(got.HTML, want) {
			t.Errorf("html is missing %q", want)
		}
	}
	if len(got.Attachments) != 1 || got.Attachments[0].ContentID != "logo" || !bytes.Equal(got.Attachments[0].Content, logo) {
		t.Error("the logo was not embedded")
	}

	if err := m.SendResetCode(i18n.WithLanguage(t.Context(), i18n.English), "ana@example.com", "Ana", "012345", 15*time.Minute); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`lang="en"`, "Hi, Ana! Enter this code", "15 minutes"} {
		if !strings.Contains(got.HTML, want) {
			t.Errorf("English html is missing %q", want)
		}
	}
	if got.Subject != "Your code to reset the password" || !strings.HasPrefix(got.Text, "Hi, Ana!") || strings.ContainsAny(got.Text+got.HTML, "ãçõéê") {
		t.Errorf("Portuguese left in the English e-mail: %q %q", got.Subject, got.Text)
	}

	status = http.StatusForbidden
	if err := m.SendResetCode(t.Context(), "ana@example.com", "Ana", "012345", time.Hour); err == nil {
		t.Error("want an error when the provider refuses the e-mail")
	}
}
