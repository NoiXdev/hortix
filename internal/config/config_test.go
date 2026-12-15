package config

import (
	"errors"
	"io/fs"
	"reflect"
	"strings"
	"testing"
	"time"
)

const (
	secretKeyValue = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	s3SecretValue  = "s3-secret-value-77c1"
	pwValue        = "hunter2-value-5d9e"
)

const fullExample = `
hub:
  listen: ":9090"
  grpc_public_addr: hub.example.com:8443
  public_url: https://hub.example.com
  secret_key: ${HORTIX_SECRET_KEY}
agent:
  name: edge-1
  hub_url: https://hub.example.com
  enroll_token_file: /run/secrets/enroll
  discovery_interval: 2m
  timezone: Europe/Berlin
targets:
  - id: main
    name: Main
    type: s3
    s3:
      endpoint: s3.example.com
      bucket: backups
      access_key: ${S3_ACCESS}
      secret_key_file: /run/secrets/s3
      path_style: true
policies:
  - id: nightly
    name: Nightly
    schedule: "0 3 * * *"
    default: true
    targets: [main]
    retention: {keep_last: 3, keep_daily: 7}
encryption:
  recipients: [age1gteuvz0fhznm2sp6qlaysdje4twtg3064xa2vprj40fl5u3nj3nswmdg92]
  keep_private_key: false
  agents:
    - name: shop-prod
      recipients: [age1wcetnf7y40kgc9u5l245trwfgcvhmh3vcrgkenmrs4hp5hsdvsmqcj895v]
users:
  - username: admin
    role: admin
    password: ${ADMIN_PW}
credentials:
  - id: shopdb
    user: backup
    password_file: /run/secrets/db
`

func mapEnv(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func mapFS(files map[string]string) func(string) ([]byte, error) {
	return func(p string) ([]byte, error) {
		if c, ok := files[p]; ok {
			return []byte(c), nil
		}
		return nil, &fs.PathError{Op: "open", Path: p, Err: fs.ErrNotExist}
	}
}

func TestLoad(t *testing.T) {
	env := map[string]string{
		"HORTIX_SECRET_KEY": secretKeyValue,
		"S3_ACCESS":         "AKIA-test",
		"ADMIN_PW":          pwValue,
	}
	files := map[string]string{
		"/run/secrets/enroll": "tok-123\n",
		"/run/secrets/s3":     s3SecretValue + "\r\n",
		"/run/secrets/db":     "dbpw",
		"/run/secrets/hook":   "hook-secret-value\n",
		"/empty":              "\n",
	}
	tests := []struct {
		name     string
		yaml     string
		path     string
		explicit bool
		env      map[string]string
		check    func(t *testing.T, f File)
		wantErr  []string
	}{
		{
			name: "full example", yaml: fullExample, env: env,
			check: func(t *testing.T, f File) {
				if f.Path != "/c.yml" {
					t.Errorf("Path = %q", f.Path)
				}
				if f.Hub.Listen != ":9090" || f.Hub.GRPCListen != ":8443" || f.Hub.SecretKey != secretKeyValue {
					t.Errorf("hub = %+v", f.Hub)
				}
				if f.Hub.DataDir != "/var/lib/hortix" || f.Agent.DataDir != "/var/lib/hortix" {
					t.Errorf("data dirs = %q %q", f.Hub.DataDir, f.Agent.DataDir)
				}
				if f.Agent.EnrollToken != "tok-123" || f.Agent.DiscoveryInterval != 2*time.Minute || f.Agent.Timezone != "Europe/Berlin" {
					t.Errorf("agent = %+v", f.Agent)
				}
				s3 := f.Targets[0].S3
				if s3.AccessKey != "AKIA-test" || s3.SecretKey != s3SecretValue || !s3.PathStyle {
					t.Errorf("s3 = %+v", s3)
				}
				if f.Policies[0].Retention.KeepDaily != 7 || !f.Policies[0].Default {
					t.Errorf("policy = %+v", f.Policies[0])
				}
				if f.Encryption.KeepPrivateKey == nil || *f.Encryption.KeepPrivateKey {
					t.Errorf("keep_private_key = %v", f.Encryption.KeepPrivateKey)
				}
				if want := []AgentKeys{{Name: "shop-prod", Recipients: []string{"age1wcetnf7y40kgc9u5l245trwfgcvhmh3vcrgkenmrs4hp5hsdvsmqcj895v"}}}; !reflect.DeepEqual(f.Encryption.Agents, want) {
					t.Errorf("encryption.agents = %+v, want %+v", f.Encryption.Agents, want)
				}
				if f.Users[0].Password != pwValue || f.Credentials[0].Password != "dbpw" {
					t.Errorf("users/credentials = %+v %+v", f.Users, f.Credentials)
				}
			},
		},
		{
			name: "defaults", yaml: "hub: {}\n", env: nil,
			check: func(t *testing.T, f File) {
				if f.Hub.Listen != ":8080" || f.Hub.GRPCListen != ":8443" || f.Agent.Timezone != "UTC" ||
					f.Agent.DiscoveryInterval != time.Minute || f.Encryption.KeepPrivateKey == nil || !*f.Encryption.KeepPrivateKey {
					t.Errorf("defaults = %+v", f)
				}
			},
		},
		{
			name: "var expanded in any string and $$ literal", env: map[string]string{"HOST": "h1"},
			yaml: "agent:\n  name: edge-${HOST}\n  hub_url: cost$$5\n",
			check: func(t *testing.T, f File) {
				if f.Agent.Name != "edge-h1" || f.Agent.HubURL != "cost$5" {
					t.Errorf("agent = %+v", f.Agent)
				}
			},
		},
		{
			name: "expanded value keeps field type", env: map[string]string{"IV": "30s"},
			yaml: "agent:\n  discovery_interval: ${IV}\n",
			check: func(t *testing.T, f File) {
				if f.Agent.DiscoveryInterval != 30*time.Second {
					t.Errorf("interval = %v", f.Agent.DiscoveryInterval)
				}
			},
		},
		{
			name: "unset var names the variable and path", yaml: "agent:\n  name: ${NOPE}\n",
			wantErr: []string{"agent.name", "NOPE"},
		},
		{
			name: "default syntax rejected", yaml: "agent:\n  name: ${X:-y}\n",
			wantErr: []string{"agent.name", "invalid variable reference"},
		},
		{
			name: "secret_key_file read", yaml: "hub:\n  secret_key_file: /run/secrets/s3\n",
			check: func(t *testing.T, f File) {
				if f.Hub.SecretKey != s3SecretValue {
					t.Errorf("secret key not read from file")
				}
			},
		},
		{
			name: "secret file missing names the path", yaml: "hub:\n  secret_key_file: /nope\n",
			wantErr: []string{"hub.secret_key_file", "/nope"},
		},
		{
			name: "empty secret file", yaml: "hub:\n  secret_key_file: /empty\n",
			wantErr: []string{"hub.secret_key_file", "/empty", "is empty"},
		},
		{
			name: "literal secret rejected", yaml: "targets:\n  - id: a\n    type: s3\n    s3:\n      bucket: b\n      access_key: ${S3_ACCESS}\n      secret_key: " + s3SecretValue + "\n",
			env:     env,
			wantErr: []string{"targets[0].s3.secret_key: secrets must come from ${VAR} or secret_key_file"},
		},
		{
			name: "literal password rejected", yaml: "users:\n  - username: a\n    role: admin\n    password: " + pwValue + "\n",
			wantErr: []string{"users[0].password: secrets must come from ${VAR} or password_file"},
		},
		{
			name: "secret value expanded from var is not literal", yaml: "hub:\n  secret_key: ${K}\n", env: map[string]string{"K": "literal-looking"},
			check: func(t *testing.T, f File) {
				if f.Hub.SecretKey != "literal-looking" {
					t.Errorf("secret key = %q", f.Hub.SecretKey)
				}
			},
		},
		{
			name: "secret and its file both set", yaml: "hub:\n  secret_key: ${K}\n  secret_key_file: /x\n", env: map[string]string{"K": "v"},
			wantErr: []string{"hub: set either secret_key or secret_key_file"},
		},
		{
			name: "env beats file", yaml: "hub:\n  grpc_listen: \":1111\"\n", env: map[string]string{"HORTIX_HUB_GRPC_LISTEN": ":2222"},
			check: func(t *testing.T, f File) {
				if f.Hub.GRPCListen != ":2222" {
					t.Errorf("grpc_listen = %q", f.Hub.GRPCListen)
				}
			},
		},
		{
			name: "env aliases", yaml: "", explicit: false,
			env: map[string]string{
				"HORTIX_SECRET_KEY": secretKeyValue, "HORTIX_HUB_URL": "https://h", "HORTIX_ENROLL_TOKEN": "t",
				"HORTIX_HELPER_IMAGE": "img:1", "HORTIX_DATA_DIR": "/d", "HORTIX_S3_BUCKET": "ignored",
			},
			check: func(t *testing.T, f File) {
				if f.Hub.SecretKey != secretKeyValue || f.Agent.HubURL != "https://h" || f.Agent.EnrollToken != "t" ||
					f.Agent.HelperImage != "img:1" || f.Hub.DataDir != "/d" || f.Agent.DataDir != "/d" {
					t.Errorf("config = %+v", f)
				}
			},
		},
		{
			name: "path-derived env beats alias", yaml: "",
			env: map[string]string{"HORTIX_DATA_DIR": "/alias", "HORTIX_HUB_DATA_DIR": "/path"},
			check: func(t *testing.T, f File) {
				if f.Hub.DataDir != "/path" || f.Agent.DataDir != "/alias" {
					t.Errorf("data dirs = %q %q", f.Hub.DataDir, f.Agent.DataDir)
				}
			},
		},
		{
			name: "env typed values", yaml: "",
			env: map[string]string{"HORTIX_AGENT_DISCOVERY_INTERVAL": "45s", "HORTIX_ENCRYPTION_KEEP_PRIVATE_KEY": "false"},
			check: func(t *testing.T, f File) {
				if f.Agent.DiscoveryInterval != 45*time.Second || *f.Encryption.KeepPrivateKey {
					t.Errorf("config = %+v", f)
				}
			},
		},
		{
			name: "env parse error names variable not value", yaml: "",
			env:     map[string]string{"HORTIX_AGENT_DISCOVERY_INTERVAL": "soon-ish"},
			wantErr: []string{"HORTIX_AGENT_DISCOVERY_INTERVAL"},
		},
		{
			name: "unknown key rejected", yaml: "hub:\n  bogus: 1\n",
			wantErr: []string{"hub.bogus: unknown key (line 2)"},
		},
		{
			name: "unknown key reports its original line", env: map[string]string{"X": "v"},
			yaml:    "# c\nagent:\n  name: ${X}\n  hub_url: u\n\n\n# c\nhub:\n  listen: \":1\"\n  grpc_listen: \":2\"\n  data_dir: /d\n  bogus: 1\n",
			wantErr: []string{"hub.bogus: unknown key (line 12)"},
		},
		{
			name: "unknown nested key path", yaml: "targets:\n  - id: a\n    s3:\n      nope: 1\n",
			wantErr: []string{"targets[0].s3.nope: unknown key (line 4)"},
		},
		{
			name: "type mismatch reports path and line", yaml: "agent:\n  name: n\n  discovery_interval: soon\npolicies:\n  - id: p\n    retention: {keep_last: many}\n    default: maybe\n",
			wantErr: []string{"agent.discovery_interval: must be a duration such as 60s (line 3)",
				"policies[0].retention.keep_last: must be an integer (line 6)", "policies[0].default: must be true or false (line 7)"},
		},
		{
			name: "notification channels",
			env:  map[string]string{"SMTP_PASSWORD": "smtp-pw-value"}, //nolint:gosec // test fixture, not a credential
			yaml: "notifications:\n" +
				"  - id: ops-mail\n    type: email\n    events: [run_failed, agent_offline]\n" +
				"    email:\n      host: smtp.example.com\n      port: 587\n      username: hortix\n" +
				"      password: ${SMTP_PASSWORD}\n      from: hortix@example.com\n      to: [ops@example.com, dev@example.com]\n" +
				"  - id: hook\n    name: Hook\n    type: webhook\n    language: de\n" +
				"    webhook:\n      url: https://hooks.example.com/x\n      signing_secret_file: /run/secrets/hook\n" +
				"policies:\n  - id: nightly\n    schedule: \"0 3 * * *\"\n    notifications: [ops-mail, hook]\n",
			check: func(t *testing.T, f File) {
				want := []Channel{
					{ID: "ops-mail", Type: "email", Language: "en", Events: []string{"run_failed", "agent_offline"},
						Email: &Email{ //nolint:gosec // test fixture, not a credential
							Host: "smtp.example.com", Port: 587, Security: "starttls", Username: "hortix",
							Password: "smtp-pw-value", From: "hortix@example.com", To: []string{"ops@example.com", "dev@example.com"}}},
					{ID: "hook", Name: "Hook", Type: "webhook", Language: "de",
						Webhook: &Webhook{URL: "https://hooks.example.com/x", SigningSecret: "hook-secret-value"}},
				}
				if !reflect.DeepEqual(f.Notifications, want) {
					t.Errorf("notifications = %+v, want %+v", f.Notifications, want)
				}
				if got := f.Policies[0].Notifications; !reflect.DeepEqual(got, []string{"ops-mail", "hook"}) {
					t.Errorf("policy notifications = %v", got)
				}
			},
		},
		{
			name:    "signing secret must not be literal",
			yaml:    "notifications:\n  - id: hook\n    type: webhook\n    webhook:\n      url: https://h.example.com\n      signing_secret: plain\n",
			wantErr: []string{"notifications[0].webhook.signing_secret: secrets must come from ${VAR} or signing_secret_file"},
		},
		{
			name:    "smtp password must not be literal",
			yaml:    "notifications:\n  - id: m\n    type: email\n    email:\n      host: h\n      from: a@b.c\n      to: [a@b.c]\n      username: u\n      password: plain\n",
			wantErr: []string{"notifications[0].email.password: secrets must come from ${VAR} or password_file"},
		},
		{
			name: "unknown channel key", yaml: "notifications:\n  - id: m\n    type: email\n    smtp: {}\n",
			wantErr: []string{"notifications[0].smtp: unknown key (line 4)"},
		},
		{
			name: "missing default path is fine", path: "/etc/hortix/hortix.yml", yaml: "<missing>",
			check: func(t *testing.T, f File) {
				if f.Path != "" || len(f.Targets) != 0 || f.Hub.Listen != ":8080" {
					t.Errorf("config = %+v", f)
				}
			},
		},
		{
			name: "missing explicit path is an error", path: "/etc/x.yml", explicit: true, yaml: "<missing>",
			wantErr: []string{"/etc/x.yml"},
		},
		{
			name: "validation errors are returned", yaml: "targets:\n  - id: A\n    type: rsync\n",
			wantErr: []string{"targets[0].id", `targets[0].type: unknown type "rsync" (use sftp)`},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := tt.path
			if path == "" {
				path = "/c.yml"
			}
			rf := mapFS(files)
			if tt.yaml != "<missing>" {
				base := rf
				rf = func(p string) ([]byte, error) {
					if p == path {
						return []byte(tt.yaml), nil
					}
					return base(p)
				}
			}
			f, err := Load(path, tt.explicit, mapEnv(tt.env), rf)
			if len(tt.wantErr) > 0 {
				if err == nil {
					t.Fatal("Load succeeded, want error")
				}
				for _, w := range tt.wantErr {
					if !strings.Contains(err.Error(), w) {
						t.Errorf("error %q missing %q", err, w)
					}
				}
				return
			}
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			tt.check(t, f)
		})
	}
}

func TestLoadErrorsNeverContainSecrets(t *testing.T) {
	// Every config below is invalid in a different way while carrying
	// resolved secret values.
	yamls := map[string]string{
		"unknown key": "hub:\n  secret_key: ${K}\n  bogus: 1\n",
		"validation":  "targets:\n  - id: BAD\n    type: s3\n    s3:\n      bucket: b\n      access_key: ${K}\n      secret_key_file: /s\n",
		"literal":     "hub:\n  secret_key: " + secretKeyValue + "\n",
		"wrong type":  "agent:\n  discovery_interval: ${K}\n",
		"both set":    "hub:\n  secret_key: ${K}\n  secret_key_file: /s\n",
		"bad env":     "hub:\n  secret_key: ${K}\n",
	}
	env := map[string]string{"K": s3SecretValue, "HORTIX_AGENT_DISCOVERY_INTERVAL": ""}
	files := map[string]string{"/s": pwValue}
	for name, y := range yamls {
		t.Run(name, func(t *testing.T) {
			e := map[string]string{"K": env["K"]}
			if name == "bad env" {
				e["HORTIX_ENROLL_TOKEN"] = ""
				e["HORTIX_AGENT_DISCOVERY_INTERVAL"] = "x" + s3SecretValue
			}
			rf := mapFS(files)
			_, err := Load("/c.yml", true, mapEnv(e), func(p string) ([]byte, error) {
				if p == "/c.yml" {
					return []byte(y), nil
				}
				return rf(p)
			})
			if err == nil {
				t.Fatal("want error")
			}
			for _, secret := range []string{s3SecretValue, pwValue, secretKeyValue} {
				// No substring of 7 or more characters may survive (yaml.v3
				// truncates echoed values to a prefix).
				for i := 0; i+7 <= len(secret); i++ {
					if strings.Contains(err.Error(), secret[i:i+7]) {
						t.Errorf("error leaks part of a secret (%q): %v", secret[i:i+7], err)
						break
					}
				}
			}
		})
	}
}

func TestLoadMissingFileErrorIsNotExist(t *testing.T) {
	_, err := Load("/x.yml", true, mapEnv(nil), mapFS(nil))
	if !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("err = %v, want it to wrap fs.ErrNotExist", err)
	}
}
