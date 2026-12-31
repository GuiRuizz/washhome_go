package config

import "testing"

func TestProductionSettings(t *testing.T) {
	base := map[string]string{
		"APP_ENV":            "production",
		"JWT_SECRET":         "0123456789abcdef0123456789abcdef",
		"DATABASE_URL":       "postgres://u:p@localhost/db",
		"SEED_DEMO":          "",
		"SEED_DEMO_PASSWORD": "",
		"ADMIN_EMAIL":        "",
		"ADMIN_PASSWORD":     "",
	}
	cases := []struct {
		name     string
		env      map[string]string
		wantErr  bool
		wantDemo bool
	}{
		{"demo data is off by default", nil, false, false},
		{"demo data can be turned on", map[string]string{"SEED_DEMO": "true", "SEED_DEMO_PASSWORD": "long-enough-password"}, false, true},
		{"demo data needs its own password", map[string]string{"SEED_DEMO": "true"}, true, false},
		{"demo password is too short", map[string]string{"SEED_DEMO": "true", "SEED_DEMO_PASSWORD": "short"}, true, false},
		{"development has demo data", map[string]string{"APP_ENV": "development"}, false, true},
		{"database is required", map[string]string{"DATABASE_URL": ""}, true, false},
		{"admin needs a password", map[string]string{"ADMIN_EMAIL": "a@b.com"}, true, false},
		{"admin password is too short", map[string]string{"ADMIN_EMAIL": "a@b.com", "ADMIN_PASSWORD": "123456"}, true, false},
		{"admin is accepted", map[string]string{"ADMIN_EMAIL": "a@b.com", "ADMIN_PASSWORD": "long-enough-password"}, false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Chdir(t.TempDir()) // no .env
			for k, v := range base {
				t.Setenv(k, v)
			}
			for k, v := range tc.env {
				t.Setenv(k, v)
			}
			cfg, err := Load()
			if (err != nil) != tc.wantErr {
				t.Fatalf("Load() error = %v, want error %v", err, tc.wantErr)
			}
			if err == nil && cfg.SeedDemo != tc.wantDemo {
				t.Fatalf("SeedDemo = %v, want %v", cfg.SeedDemo, tc.wantDemo)
			}
		})
	}
}
