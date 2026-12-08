package config

import (
	"io/fs"
	"testing"
)

func TestLoadEnv(t *testing.T) {
	files := map[string]string{
		"/custom/hortix.yml": "agent:\n  name: custom\n",
		DefaultPath:          "agent:\n  name: default\n",
	}
	tests := []struct {
		name     string
		env      string // HORTIX_CONFIG
		files    map[string]string
		wantName string
		wantPath string
		wantErr  bool
	}{
		{name: "HORTIX_CONFIG names the file", env: "/custom/hortix.yml", files: files, wantName: "custom", wantPath: "/custom/hortix.yml"},
		{name: "default path", files: files, wantName: "default", wantPath: DefaultPath},
		{name: "missing default file is empty", files: map[string]string{}, wantPath: ""},
		{name: "missing explicit file is an error", env: "/nope.yml", files: files, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			getenv := func(k string) string {
				if k == "HORTIX_CONFIG" {
					return tt.env
				}
				return ""
			}
			read := func(p string) ([]byte, error) {
				if s, ok := tt.files[p]; ok {
					return []byte(s), nil
				}
				return nil, fs.ErrNotExist
			}
			f, err := LoadEnv(getenv, read)
			if tt.wantErr {
				if err == nil {
					t.Fatal("LoadEnv succeeded")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if f.Agent.Name != tt.wantName || f.Path != tt.wantPath {
				t.Errorf("name %q path %q, want %q %q", f.Agent.Name, f.Path, tt.wantName, tt.wantPath)
			}
		})
	}
}
