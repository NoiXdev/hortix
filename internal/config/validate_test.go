package config

import (
	"strings"
	"testing"

	"filippo.io/age"
)

func validFile() File {
	f := File{}
	f.Agent.Timezone = "UTC"
	f.Agent.DiscoveryInterval = 60e9
	f.Targets = []Target{{ID: "main", Type: "s3", S3: &S3{Bucket: "b", AccessKey: "a", SecretKey: "s"}}}
	f.Policies = []Policy{{ID: "nightly", Schedule: "0 3 * * *", Targets: []string{"main"}}}
	f.Users = []User{{Username: "admin", Role: "admin", Password: "0123456789"}}
	f.Credentials = []Credential{{ID: "db", User: "u", Password: "p"}}
	return f
}

func TestValidate(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(f *File)
		want   string // substring of one error; "" means valid
	}{
		{"valid", func(*File) {}, ""},
		{"bad target id", func(f *File) { f.Targets[0].ID = "Bad ID" }, "targets[0].id: must match"},
		{"empty target id", func(f *File) { f.Targets[0].ID = "" }, "targets[0].id: must match"},
		{"duplicate target id", func(f *File) { f.Targets = append(f.Targets, f.Targets[0]) }, `targets[1].id: duplicate id "main"`},
		{"duplicate target name", func(f *File) {
			f.Targets[0].Name = "Main"
			f.Targets = append(f.Targets, Target{ID: "b", Name: "Main", Type: "s3", S3: &S3{Bucket: "b", AccessKey: "a", SecretKey: "s"}})
		}, `targets[1].name: duplicate name "Main"`},
		{"target name equals another target's defaulted name", func(f *File) {
			f.Targets = append(f.Targets, Target{ID: "b", Name: "main", Type: "s3", S3: &S3{Bucket: "b", AccessKey: "a", SecretKey: "s"}})
		}, `targets[1].name: duplicate name "main"`},
		{"distinct target names", func(f *File) {
			f.Targets[0].Name = "Main"
			f.Targets = append(f.Targets, Target{ID: "b", Name: "B", Type: "s3", S3: &S3{Bucket: "b", AccessKey: "a", SecretKey: "s"}})
		}, ""},
		{"duplicate policy name", func(f *File) {
			f.Policies[0].Name = "Nightly"
			f.Policies = append(f.Policies, Policy{ID: "p2", Name: "Nightly", Schedule: "@daily"})
		}, `policies[1].name: duplicate name "Nightly"`},
		{"policy defaulted name equals another name", func(f *File) {
			f.Policies = append(f.Policies, Policy{Schedule: "@daily", ID: "p2", Name: "nightly"})
		}, `policies[1].name: duplicate name "nightly"`},
		{"target and policy may share a name", func(f *File) {
			f.Targets[0].Name = "Same"
			f.Policies[0].Name = "Same"
		}, ""},
		{"rsync target", func(f *File) { f.Targets[0].Type = "rsync" }, `targets[0].type: unknown type "rsync" (use sftp)`},
		{"unknown target type", func(f *File) { f.Targets[0].Type = "gcs" }, `targets[0].type: unknown type "gcs"`},
		{"s3 block missing", func(f *File) { f.Targets[0].S3 = nil }, "targets[0].s3: required for type s3"},
		{"s3 bucket missing", func(f *File) { f.Targets[0].S3.Bucket = "" }, "targets[0].s3.bucket: required"},
		{"s3 secret missing", func(f *File) { f.Targets[0].S3.SecretKey = "" }, "targets[0].s3.secret_key: required"},
		{"bad policy id", func(f *File) { f.Policies[0].ID = "-x" }, "policies[0].id: must match"},
		{"duplicate policy id", func(f *File) { f.Policies = append(f.Policies, f.Policies[0]) }, "policies[1].id: duplicate"},
		{"policy target unknown", func(f *File) { f.Policies[0].Targets = []string{"ghost"} }, `policies[0].targets[0]: unknown target "ghost"`},
		{"schedule invalid", func(f *File) { f.Policies[0].Schedule = "every day" }, "policies[0].schedule:"},
		{"schedule six fields", func(f *File) { f.Policies[0].Schedule = "0 0 3 * * *" }, "policies[0].schedule:"},
		{"schedule descriptor ok", func(f *File) { f.Policies[0].Schedule = "@daily" }, ""},
		{"schedule tz prefix", func(f *File) { f.Policies[0].Schedule = "CRON_TZ=Europe/Berlin 0 3 * * *" }, "policies[0].schedule: timezone prefixes are not supported; set agent.timezone"},
		{"two defaults", func(f *File) {
			f.Policies[0].Default = true
			f.Policies = append(f.Policies, Policy{ID: "p2", Schedule: "@daily", Default: true})
		}, "policies[1].default: only one policy may be the default"},
		{"negative retention", func(f *File) { f.Policies[0].Retention.KeepLast = -1 }, "policies[0].retention.keep_last: must not be negative"},
		{"bad recipient", func(f *File) { f.Encryption.Recipients = []string{"nonsense"} }, "encryption.recipients[0]:"},
		{"good recipient", func(f *File) {
			f.Encryption.Recipients = []string{"age1gteuvz0fhznm2sp6qlaysdje4twtg3064xa2vprj40fl5u3nj3nswmdg92"}
		}, ""},
		{"bad role", func(f *File) { f.Users[0].Role = "root" }, `users[0].role: must be admin or viewer`},
		{"user without name", func(f *File) { f.Users[0].Username = "" }, "users[0].username: required"},
		{"duplicate user", func(f *File) { f.Users = append(f.Users, f.Users[0]) }, "users[1].username: duplicate"},
		{"duplicate user in another case", func(f *File) {
			f.Users = append(f.Users, User{Username: "Admin", Role: "viewer", Password: "0123456789"})
		}, "users[1].username: duplicate"},
		{"username with a space", func(f *File) { f.Users[0].Username = "the admin" }, "users[0].username: must be 1-64 characters of"},
		{"username too long", func(f *File) { f.Users[0].Username = strings.Repeat("a", 65) }, "users[0].username: must be 1-64 characters of"},
		{"username of allowed characters", func(f *File) { f.Users[0].Username = "ops.admin_1@example-org" }, ""},
		{"user without password", func(f *File) { f.Users[0].Password = "" }, "users[0].password: required"},
		{"user password too short", func(f *File) { f.Users[0].Password = "012345678" }, "users[0].password: must be at least 10 characters"},
		{"user password of ten runes", func(f *File) { f.Users[0].Password = "ääääääääää" }, ""},
		{"user password of nine runes", func(f *File) { f.Users[0].Password = "äääääääää" }, "users[0].password: must be at least 10 characters"},
		{"bad credential id", func(f *File) { f.Credentials[0].ID = "X" }, "credentials[0].id: must match"},
		{"duplicate credential", func(f *File) { f.Credentials = append(f.Credentials, f.Credentials[0]) }, "credentials[1].id: duplicate"},
		{"credential jobs", func(f *File) { f.Credentials[0].Jobs = []string{"shop", "billing-2"} }, ""},
		{"bad credential job", func(f *File) { f.Credentials[0].Jobs = []string{"Shop"} }, "credentials[0].jobs[0]: must be a job name"},
		{"duplicate credential job", func(f *File) { f.Credentials[0].Jobs = []string{"shop", "shop"} }, "credentials[0].jobs[1]: duplicate"},
		{"bad timezone", func(f *File) { f.Agent.Timezone = "Mars/Base" }, "agent.timezone:"},
		{"interval too small", func(f *File) { f.Agent.DiscoveryInterval = 5e9 }, "agent.discovery_interval: must be at least 10s"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := validFile()
			tt.mutate(&f)
			errs := Validate(f)
			if tt.want == "" {
				if len(errs) != 0 {
					t.Fatalf("errors = %v, want none", errs)
				}
				return
			}
			for _, e := range errs {
				if strings.Contains(e.Error(), tt.want) {
					return
				}
			}
			t.Fatalf("errors = %v, want one containing %q", errs, tt.want)
		})
	}
}

const (
	testRecipientA = "age1gteuvz0fhznm2sp6qlaysdje4twtg3064xa2vprj40fl5u3nj3nswmdg92"
	testRecipientB = "age1wcetnf7y40kgc9u5l245trwfgcvhmh3vcrgkenmrs4hp5hsdvsmqcj895v"
)

func TestValidateEncryptionAgents(t *testing.T) {
	hybrid, err := age.GenerateHybridIdentity()
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name   string
		agents []AgentKeys
		want   string // substring of one error; "" means valid
	}{
		{"valid entry", []AgentKeys{{Name: "shop", Recipients: []string{testRecipientA, " " + testRecipientB + " "}}}, ""},
		{"duplicate key in one entry", []AgentKeys{{Name: "shop", Recipients: []string{testRecipientA, testRecipientA}}}, ""},
		{"empty name", []AgentKeys{{Name: "", Recipients: []string{testRecipientA}}}, "encryption.agents[0].name: required"},
		{"blank name", []AgentKeys{{Name: "  ", Recipients: []string{testRecipientA}}}, "encryption.agents[0].name: required"},
		{"duplicate name", []AgentKeys{
			{Name: "shop", Recipients: []string{testRecipientA}},
			{Name: "shop", Recipients: []string{testRecipientB}},
		}, `encryption.agents[1].name: duplicate name "shop"`},
		{"empty recipients", []AgentKeys{{Name: "shop"}}, "encryption.agents[0].recipients: at least one recipient required"},
		{"bad recipient", []AgentKeys{{Name: "shop", Recipients: []string{testRecipientA, "nonsense"}}},
			"encryption.agents[0].recipients[1]: invalid age recipient"},
		{"comment line in a recipient", []AgentKeys{{Name: "shop", Recipients: []string{"# note\n" + testRecipientA}}},
			"encryption.agents[0].recipients[0]: invalid age recipient: must be a single line"},
		{"post-quantum key", []AgentKeys{{Name: "shop", Recipients: []string{testRecipientA, hybrid.Recipient().String()}}},
			"encryption.agents[0].recipients[1]: " + pqAgentKey},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := validFile()
			f.Encryption.Agents = tt.agents
			errs := Validate(f)
			if tt.want == "" {
				if len(errs) != 0 {
					t.Fatalf("errors = %v, want none", errs)
				}
				return
			}
			for _, e := range errs {
				if strings.Contains(e.Error(), tt.want) {
					return
				}
			}
			t.Fatalf("errors = %v, want one containing %q", errs, tt.want)
		})
	}
}

// pqAgentKey is the error of a post-quantum per-host key.
const pqAgentKey = "post-quantum keys cannot be combined with the hub's key; use an X25519 key (age1...)"

// A post-quantum key stays valid in the global encryption.recipients.
func TestValidateGlobalHybridRecipient(t *testing.T) {
	hybrid, err := age.GenerateHybridIdentity()
	if err != nil {
		t.Fatal(err)
	}
	f := validFile()
	f.Encryption.Recipients = []string{hybrid.Recipient().String()}
	if errs := Validate(f); len(errs) != 0 {
		t.Fatalf("errors = %v, want none", errs)
	}
}

func TestCanonicalAgentRecipient(t *testing.T) {
	hybrid, err := age.GenerateHybridIdentity()
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name, in, want, wantErr string
	}{
		{"x25519", testRecipientA, testRecipientA, ""},
		{"surrounding space", " " + testRecipientA + " \r\n", testRecipientA, ""},
		{"hybrid", hybrid.Recipient().String(), "", pqAgentKey},
		{"comment line", "# note\n" + testRecipientA, "", "invalid age recipient: must be a single line"},
		{"nonsense", "nonsense", "", "invalid age recipient"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := CanonicalAgentRecipient(tt.in)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("CanonicalAgentRecipient(%q) = %q, %v; want an error containing %q", tt.in, got, err, tt.wantErr)
				}
				return
			}
			if err != nil || got != tt.want {
				t.Fatalf("CanonicalAgentRecipient(%q) = %q, %v; want %q", tt.in, got, err, tt.want)
			}
		})
	}
}

func TestCanonicalRecipient(t *testing.T) {
	hybrid, err := age.GenerateHybridIdentity()
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name, in, want string
	}{
		{"x25519", testRecipientA, testRecipientA},
		{"surrounding space", " " + testRecipientA + " \r\n", testRecipientA},
		{"hybrid", "\t" + hybrid.Recipient().String(), hybrid.Recipient().String()},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := CanonicalRecipient(tt.in)
			if err != nil || got != tt.want {
				t.Fatalf("CanonicalRecipient(%q) = %q, %v; want %q", tt.in, got, err, tt.want)
			}
		})
	}
	if got, err := CanonicalRecipient("# note\n" + testRecipientA); err == nil {
		t.Fatalf("CanonicalRecipient with a comment line = %q, want an error", got)
	}
}

func TestValidRecipient(t *testing.T) {
	hybrid, err := age.GenerateHybridIdentity()
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name string
		in   string
		want string // substring of the error; "" means valid
	}{
		{"x25519", testRecipientA, ""},
		{"surrounding space", "  " + testRecipientA + "\n", ""},
		{"hybrid", hybrid.Recipient().String(), ""},
		{"empty", "", "invalid age recipient"},
		{"comment only", "# key", "invalid age recipient"},
		{"nonsense", "nonsense", "invalid age recipient"},
		{"two keys", testRecipientA + "\n" + testRecipientB, "invalid age recipient: must be a single line"},
		{"comment line", "# note\n" + testRecipientA, "invalid age recipient: must be a single line"},
		{"inner carriage return", testRecipientA + "\r" + testRecipientB, "invalid age recipient: must be a single line"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidRecipient(tt.in)
			if tt.want == "" {
				if err != nil {
					t.Fatalf("ValidRecipient(%q) = %v, want nil", tt.in, err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("ValidRecipient(%q) = %v, want an error containing %q", tt.in, err, tt.want)
			}
		})
	}
}
