package target_test

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"

	"github.com/noixdev/hortix/internal/agentpb"
	"github.com/noixdev/hortix/internal/target"
)

func TestFromSpec(t *testing.T) {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	block, err := ssh.MarshalPrivateKey(priv, "")
	if err != nil {
		t.Fatal(err)
	}
	key := string(pem.EncodeToMemory(block))
	sftp := func(mut func(s *agentpb.SFTPSpec)) *agentpb.TargetSpec {
		s := &agentpb.SFTPSpec{Host: "backup.example.com", Port: 23, User: "u123", Path: "/backups",
			PrivateKey: key, HostKey: "SHA256:uNiVztksCsDhcc0u9e8BujQXVUpKZIDTMczCvj3tD2s"}
		mut(s)
		return &agentpb.TargetSpec{Id: "box", Name: "Box", Type: "sftp", Sftp: s}
	}
	tests := []struct {
		name    string
		spec    *agentpb.TargetSpec
		wantErr string
	}{
		{name: "s3", spec: &agentpb.TargetSpec{Id: "box", Type: "s3", S3: &agentpb.S3Spec{
			Endpoint: "s3.example.test", Region: "eu-1", Bucket: "bkt", AccessKey: "AK", SecretKey: "SK"}}},
		{name: "s3", spec: &agentpb.TargetSpec{Id: "box", Type: "s3", S3: &agentpb.S3Spec{
			Endpoint: "s3.example.test", Region: "eu-1", Bucket: "bkt", AccessKey: "AK", SecretKey: "SK"}}},
		{name: "sftp", spec: sftp(func(*agentpb.SFTPSpec) {})},
		{name: "sftp default port", spec: sftp(func(s *agentpb.SFTPSpec) { s.Port = 0 })},
		{name: "sftp bad key", spec: sftp(func(s *agentpb.SFTPSpec) { s.PrivateKey = "PK-not-a-key" }),
			wantErr: `sftp target "box": private key is not a valid OpenSSH private key`},
		{name: "sftp without its block", spec: &agentpb.TargetSpec{Id: "box", Type: "sftp"},
			wantErr: `target box: type "sftp" is not supported`},
		{name: "s3 without its block", spec: &agentpb.TargetSpec{Id: "box", Type: "s3", Sftp: &agentpb.SFTPSpec{}},
			wantErr: `target box: type "s3" is not supported`},
		{name: "ftp", spec: &agentpb.TargetSpec{Id: "box", Type: "ftp"},
			wantErr: `target box: type "ftp" is not supported`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tg, err := target.FromSpec(tt.spec)
			if tt.wantErr != "" {
				if err == nil || err.Error() != tt.wantErr {
					t.Fatalf("err = %v, want %q", err, tt.wantErr)
				}
				if strings.Contains(err.Error(), "PK-") || strings.Contains(err.Error(), "PRIVATE KEY") {
					t.Fatalf("err = %v carries the key", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("FromSpec: %v", err)
			}
			if tg.Name() != "box" {
				t.Fatalf("name = %q, want box", tg.Name())
			}
		})
	}
}
