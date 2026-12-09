package config

import (
	"fmt"
	"strings"
	"testing"
)

// testHostKey is a well-formed SHA256 host key fingerprint.
const testHostKey = "SHA256:uNiVztksCsDhcc0u9e8BujQXVUpKZIDTMczCvj3tD2s"

func sftpTarget() Target {
	return Target{ID: "box", Type: "sftp", SFTP: &SFTP{
		Host: "backup.example.com", Port: 23, User: "u123", Path: "/backups",
		PrivateKey: "-----BEGIN OPENSSH PRIVATE KEY-----", HostKey: testHostKey,
	}}
}

func TestValidateSFTPTarget(t *testing.T) {
	tests := []struct {
		name string
		mut  func(*Target)
		want string // exact text of the only error; "" means valid
	}{
		{"valid", func(*Target) {}, ""},
		{"default port", func(t *Target) { t.SFTP.Port = 0 }, ""},
		{"highest port", func(t *Target) { t.SFTP.Port = 65535 }, ""},
		{"block missing", func(t *Target) { t.SFTP = nil }, "sftp: required for type sftp"},
		{"host missing", func(t *Target) { t.SFTP.Host = "" }, "sftp.host: required"},
		{"user missing", func(t *Target) { t.SFTP.User = "" }, "sftp.user: required"},
		{"path missing", func(t *Target) { t.SFTP.Path = "" }, "sftp.path: required"},
		{"private key missing", func(t *Target) { t.SFTP.PrivateKey = "" }, "sftp.private_key: required"},
		{"host key missing", func(t *Target) { t.SFTP.HostKey = "" }, "sftp.host_key: required"},
		{"host key without prefix", func(t *Target) { t.SFTP.HostKey = strings.TrimPrefix(testHostKey, "SHA256:") },
			"sftp.host_key: must be a SHA256 fingerprint (SHA256:<43 base64 characters>), as ssh-keygen -lf prints it"},
		{"host key too short", func(t *Target) { t.SFTP.HostKey = testHostKey[:len(testHostKey)-1] },
			"sftp.host_key: must be a SHA256 fingerprint (SHA256:<43 base64 characters>), as ssh-keygen -lf prints it"},
		{"host key MD5", func(t *Target) { t.SFTP.HostKey = "MD5:16:27:ac:a5:76:28:2d:36:63:1b:56:4d:eb:df:a6:48" },
			"sftp.host_key: must be a SHA256 fingerprint (SHA256:<43 base64 characters>), as ssh-keygen -lf prints it"},
		{"port too high", func(t *Target) { t.SFTP.Port = 70000 }, "sftp.port: must be between 1 and 65535 (0 means 22)"},
		{"port negative", func(t *Target) { t.SFTP.Port = -1 }, "sftp.port: must be between 1 and 65535 (0 means 22)"},
		{"rsync", func(t *Target) { t.Type = "rsync" }, `type: unknown type "rsync" (use sftp)`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tg := sftpTarget()
			tt.mut(&tg)
			errs := ValidateTarget(tg)
			if tt.want == "" {
				if len(errs) != 0 {
					t.Fatalf("errors = %v, want none", errs)
				}
				return
			}
			if len(errs) != 1 || errs[0].Error() != tt.want {
				t.Fatalf("errors = %s, want exactly [%s]", fmt.Sprint(errs), tt.want)
			}
		})
	}
}

func TestLoadSFTPTarget(t *testing.T) {
	const key = "-----BEGIN OPENSSH PRIVATE KEY-----\nb3BlbnNzaC1rZXktdjEAAAAA-7f3e\n-----END OPENSSH PRIVATE KEY-----"
	target := func(keyLine string) string {
		return "targets:\n  - id: box\n    type: sftp\n    sftp:\n      host: backup.example.com\n      port: 23\n" +
			"      user: u123\n      path: /backups\n      host_key: " + testHostKey + "\n      " + keyLine + "\n"
	}
	files := map[string]string{"/run/secrets/sftp": key + "\n"}
	tests := []struct {
		name    string
		yaml    string
		env     map[string]string
		wantErr string
	}{
		{name: "key from a file", yaml: target("private_key_file: /run/secrets/sftp")},
		{name: "key from the environment", yaml: target("private_key: ${SFTP_KEY}"), env: map[string]string{"SFTP_KEY": key}},
		{name: "literal key refused", yaml: target("private_key: not-from-a-variable"),
			wantErr: "targets[0].sftp.private_key: secrets must come from ${VAR} or private_key_file"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rf := mapFS(files)
			f, err := Load("/c.yml", true, mapEnv(tt.env), func(p string) ([]byte, error) {
				if p == "/c.yml" {
					return []byte(tt.yaml), nil
				}
				return rf(p)
			})
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want it to contain %q", err, tt.wantErr)
				}
				if strings.Contains(err.Error(), "not-from-a-variable") {
					t.Fatalf("err = %v echoes the literal secret", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			want := SFTP{Host: "backup.example.com", Port: 23, User: "u123", Path: "/backups", PrivateKey: key, HostKey: testHostKey}
			if got := f.Targets[0].SFTP; got == nil || *got != want {
				t.Fatalf("sftp = %+v, want %+v", got, want)
			}
		})
	}
}
