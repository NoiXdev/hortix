package config

import (
	"os"
	"path/filepath"
	"testing"
)

// The shipped example must validate once the documented environment and
// secret files exist, so it cannot rot.
func TestComposeExampleValidates(t *testing.T) {
	path := filepath.Join("..", "..", "deploy", "compose", "hortix.example.yml")
	env := map[string]string{
		"HORTIX_SECRET_KEY": "000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f",
		"S3_ACCESS_KEY":     "example-access-key",
		"SHOP_DB_PASSWORD":  "example-db-password",
	}
	secrets := map[string]string{
		"/run/secrets/s3_secret_key":         "example-secret-key\n",
		"/run/secrets/hortix_admin_password": "example-admin-password\n",
	}
	readFile := func(name string) ([]byte, error) {
		if s, ok := secrets[name]; ok {
			return []byte(s), nil
		}
		if name != path {
			t.Errorf("the example reads %s: document it and add it here", name)
		}
		return os.ReadFile(name) //nolint:gosec // the test's own fixture path
	}
	tests := []struct {
		name   string
		getenv func(string) string
	}{
		{"documented environment", func(k string) string { return env[k] }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := Load(path, true, tt.getenv, readFile); err != nil {
				t.Fatalf("example does not validate:\n%v", err)
			}
		})
	}
}
