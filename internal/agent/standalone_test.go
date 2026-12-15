package agent

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/noixdev/hortix/internal/agentpb"
	"github.com/noixdev/hortix/internal/config"
	"github.com/noixdev/hortix/internal/policyrev"
)

func standaloneFile() config.File {
	return config.File{
		Agent: config.Agent{Timezone: "Europe/Berlin"},
		Targets: []config.Target{
			{ID: "offsite", Type: "s3", S3: &config.S3{Endpoint: "s3.example", Region: "eu", Bucket: "b2", Prefix: "p",
				AccessKey: "AK2", SecretKey: "SK2", PathStyle: true, Insecure: true}},
			{ID: "local", Name: "Local MinIO", Type: "s3", S3: &config.S3{Bucket: "b1", AccessKey: "AK1", SecretKey: "SK1"}},
		},
		Policies: []config.Policy{
			{ID: "nightly", Schedule: "0 3 * * *", Default: true, Targets: []string{"offsite", "local"},
				Retention: config.Retention{KeepLast: 1, KeepDaily: 7, KeepWeekly: 4, KeepMonthly: 12}},
			{ID: "hourly", Name: "Hourly", Schedule: "@hourly", Targets: []string{"local"}},
		},
		Encryption: config.Encryption{Recipients: []string{"age1z", "age1a"}},
		Credentials: []config.Credential{
			{ID: "pg", User: "postgres", Password: "PW-PG", Jobs: []string{"shop", "billing"}},
			{ID: "maria", User: "root", Password: "PW-M"},
		},
	}
}

func TestStandalonePolicyFromFile(t *testing.T) {
	want := &agentpb.EffectivePolicy{
		Recipients: []string{"age1z", "age1a"},
		Timezone:   "Europe/Berlin",
		Targets: []*agentpb.TargetSpec{
			{Id: "local", Name: "Local MinIO", Type: "s3", S3: &agentpb.S3Spec{Bucket: "b1", AccessKey: "AK1", SecretKey: "SK1"}},
			{Id: "offsite", Name: "offsite", Type: "s3", S3: &agentpb.S3Spec{Endpoint: "s3.example", Region: "eu", Bucket: "b2",
				Prefix: "p", AccessKey: "AK2", SecretKey: "SK2", PathStyle: true, Insecure: true}},
		},
		Policies: []*agentpb.PolicySpec{
			{Id: "hourly", Name: "Hourly", Schedule: "@hourly", TargetIds: []string{"local"}},
			{Id: "nightly", Name: "nightly", Schedule: "0 3 * * *", TargetIds: []string{"offsite", "local"},
				KeepLast: 1, KeepDaily: 7, KeepWeekly: 4, KeepMonthly: 12},
		},
		DefaultPolicyId: "nightly",
		Credentials: []*agentpb.CredentialSpec{
			{Id: "maria", User: "root", Password: "PW-M"},
			{Id: "pg", User: "postgres", Password: "PW-PG", Jobs: []string{"billing", "shop"}},
		},
	}
	noDefault := standaloneFile()
	noDefault.Policies[0].Default = false
	wantNoDefault := proto.Clone(want).(*agentpb.EffectivePolicy)
	wantNoDefault.DefaultPolicyId = ""
	noRecipients := standaloneFile()
	noRecipients.Encryption.Recipients = nil

	tests := []struct {
		name    string
		file    config.File
		want    *agentpb.EffectivePolicy
		wantErr string
	}{
		{name: "full file", file: standaloneFile(), want: want},
		{name: "no default policy", file: noDefault, want: wantNoDefault},
		{name: "no recipients", file: noRecipients, wantErr: "standalone mode needs encryption.recipients"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := StandalonePolicy(tt.file)
			if tt.wantErr != "" {
				if err == nil || err.Error() != tt.wantErr {
					t.Fatalf("err = %v, want %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			rev := got.GetRevision()
			wantRev, err := policyrev.Revision(tt.want)
			if err != nil {
				t.Fatal(err)
			}
			if rev == "" || rev != wantRev {
				t.Fatalf("revision = %q, want %q", rev, wantRev)
			}
			got.Revision = ""
			if !proto.Equal(got, tt.want) {
				t.Fatalf("policy =\n%v\nwant\n%v", got, tt.want)
			}
			if len(got.GetAssignments()) != 0 {
				t.Fatalf("assignments = %v, want none", got.GetAssignments())
			}
		})
	}
}

func TestLogResult(t *testing.T) {
	at := time.Date(2026, 12, 8, 3, 0, 0, 0, time.UTC)
	tests := []struct {
		name string
		r    *agentpb.RunResult
	}{
		{name: "minimal", r: &agentpb.RunResult{RunId: runA, Job: "shop", Status: agentpb.Status_STATUS_SKIPPED_BUSY}},
		{name: "full", r: &agentpb.RunResult{
			RunId: runA, Job: "shop", Trigger: agentpb.Trigger_TRIGGER_SCHEDULE, Status: agentpb.Status_STATUS_PARTIAL,
			StartedAt: timestamppb.New(at), FinishedAt: timestamppb.New(at.Add(time.Minute)),
			ArchiveName: "shop-20261208T030000Z.tar.zst.age", SizeBytes: 42,
			Steps:        []*agentpb.Step{{Name: "archive", Ok: true, DurationMs: 12}},
			Targets:      []*agentpb.TargetOutcome{{TargetId: "a", Uploaded: true}, {TargetId: "b", Error: "upload failed\nsecond line"}},
			Warnings:     []string{"w1", "multi\nline"},
			Problems:     []*agentpb.Problem{{Container: "c", Label: "hortix.x", Message: "bad"}},
			ManifestJson: []byte(`{"a":1}`), Error: "1 of 2 targets failed",
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			if err := LogResult(&buf, tt.r); err != nil {
				t.Fatal(err)
			}
			line := buf.String()
			if !strings.HasSuffix(line, "\n") || strings.Count(line, "\n") != 1 {
				t.Fatalf("output is not one line: %q", line)
			}
			got := &agentpb.RunResult{}
			if err := protojson.Unmarshal([]byte(line), got); err != nil {
				t.Fatalf("not protojson: %v", err)
			}
			if !proto.Equal(got, tt.r) {
				t.Fatalf("round trip = %v, want %v", got, tt.r)
			}
		})
	}
}

func TestStandaloneSFTPTarget(t *testing.T) {
	const hostKey = "SHA256:uNiVztksCsDhcc0u9e8BujQXVUpKZIDTMczCvj3tD2s"
	f := standaloneFile()
	f.Targets = []config.Target{
		// An S3 block left on an SFTP target is not carried along.
		{ID: "box", Name: "Box", Type: "sftp", S3: &config.S3{Bucket: "stray", AccessKey: "AK", SecretKey: "SK"},
			SFTP: &config.SFTP{Host: "backup.example.com", Port: 23, User: "u123", Path: "/backups", PrivateKey: "PK", HostKey: hostKey}},
		{ID: "local", Type: "s3", S3: &config.S3{Bucket: "b1", AccessKey: "AK1", SecretKey: "SK1"},
			SFTP: &config.SFTP{Host: "stray"}},
	}
	got, err := StandalonePolicy(f)
	if err != nil {
		t.Fatal(err)
	}
	want := []*agentpb.TargetSpec{
		{Id: "box", Name: "Box", Type: "sftp", Sftp: &agentpb.SFTPSpec{
			Host: "backup.example.com", Port: 23, User: "u123", Path: "/backups", PrivateKey: "PK", HostKey: hostKey}},
		{Id: "local", Name: "local", Type: "s3", S3: &agentpb.S3Spec{Bucket: "b1", AccessKey: "AK1", SecretKey: "SK1"}},
	}
	if len(got.GetTargets()) != len(want) {
		t.Fatalf("targets = %v, want %v", got.GetTargets(), want)
	}
	for i := range want {
		if !proto.Equal(got.GetTargets()[i], want[i]) {
			t.Fatalf("targets[%d] = %v, want %v", i, got.GetTargets()[i], want[i])
		}
	}
}
