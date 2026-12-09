package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadDotEnv(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".env")
	content := `# a comment line
APP_ENV=development          # development | production
PORT=8090
QUOTED="value with # hash"
URL=https://example.com/path#fragment
EMPTY=
export EXPORTED=yes
`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write .env: %v", err)
	}

	keys := []string{
		"APP_ENV", "PORT", "QUOTED", "URL", "EMPTY", "EXPORTED",
	}
	for _, key := range keys {
		old, existed := os.LookupEnv(key)
		_ = os.Unsetenv(key)
		t.Cleanup(func() {
			if existed {
				_ = os.Setenv(key, old)
			} else {
				_ = os.Unsetenv(key)
			}
		})
	}

	if err := loadDotEnv(path); err != nil {
		t.Fatalf("load .env: %v", err)
	}

	cases := map[string]string{
		"APP_ENV":  "development",
		"PORT":     "8090",
		"QUOTED":   "value with # hash",
		"URL":      "https://example.com/path#fragment",
		"EMPTY":    "",
		"EXPORTED": "yes",
	}
	for key, want := range cases {
		if got := os.Getenv(key); got != want {
			t.Errorf("%s = %q, want %q", key, got, want)
		}
	}
}
