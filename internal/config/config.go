// Package config loads, resolves and validates the hortix YAML configuration
// ("configuration as code").
//
// Load order: read the YAML, expand ${VAR}, resolve <field>_file secrets,
// apply HORTIX_<PATH> environment overrides, apply defaults, validate.
//
// Every scalar key can be overridden through the environment as
// HORTIX_<PATH>, with the path upper-cased and dots turned into underscores
// (hub.grpc_listen is HORTIX_HUB_GRPC_LISTEN). Lists cannot be set through the
// environment. The following short names are aliases; when both the
// path-derived name and the alias are set, the path-derived name wins:
//
//	HORTIX_SECRET_KEY    hub.secret_key
//	HORTIX_HUB_URL       agent.hub_url
//	HORTIX_ENROLL_TOKEN  agent.enroll_token
//	HORTIX_HELPER_IMAGE  agent.helper_image
//	HORTIX_DATA_DIR      hub.data_dir and agent.data_dir
//
// Other HORTIX_* variables (HORTIX_S3_*, HORTIX_AGENT_ID, ...) belong to the
// Plan 1 commands and are ignored here.
package config

import "time"

// File is the whole configuration file.
type File struct {
	Hub         Hub          `yaml:"hub"`
	Agent       Agent        `yaml:"agent"`
	Targets     []Target     `yaml:"targets"`
	Policies    []Policy     `yaml:"policies"`
	Encryption  Encryption   `yaml:"encryption"`
	Users       []User       `yaml:"users"`
	Credentials []Credential `yaml:"credentials"`
	// Notifications are the notification channels policies route their
	// jobs' events to.
	Notifications []Channel `yaml:"notifications"`
	// Path is the file the config came from, "" if none.
	Path string `yaml:"-"`
}

// Hub configures the hub process. SecretKey is the master key (also settable
// as secret_key_file).
type Hub struct {
	Listen         string `yaml:"listen"`
	GRPCListen     string `yaml:"grpc_listen"`
	GRPCPublicAddr string `yaml:"grpc_public_addr"`
	PublicURL      string `yaml:"public_url"`
	DataDir        string `yaml:"data_dir"`
	SecretKey      string `yaml:"secret_key"`
	// MissedGrace is how long after its slot a scheduled run may start
	// before the hub records it as missed.
	MissedGrace time.Duration `yaml:"missed_grace"`
	// MetricsToken is the bearer token of /metrics and /health, which are
	// off while it is empty (also settable as metrics_token_file).
	MetricsToken string `yaml:"metrics_token"`
}

// Agent configures the agent process. EnrollToken is also settable as
// enroll_token_file.
type Agent struct {
	Name              string        `yaml:"name"`
	HubURL            string        `yaml:"hub_url"`
	EnrollToken       string        `yaml:"enroll_token"`
	DataDir           string        `yaml:"data_dir"`
	Timezone          string        `yaml:"timezone"`
	HelperImage       string        `yaml:"helper_image"`
	DiscoveryInterval time.Duration `yaml:"discovery_interval"`
}

// Target types.
const (
	TypeS3   = "s3"
	TypeSFTP = "sftp"
)

// Target is a storage target of type s3 or sftp; the block that matches the
// type configures it, and the other one is ignored.
type Target struct {
	ID   string `yaml:"id"`
	Name string `yaml:"name"`
	Type string `yaml:"type"`
	S3   *S3    `yaml:"s3"`
	SFTP *SFTP  `yaml:"sftp"`
}

// S3 is the S3 target configuration. AccessKey and SecretKey are secret
// fields (access_key_file, secret_key_file).
type S3 struct {
	Endpoint  string `yaml:"endpoint"`
	Region    string `yaml:"region"`
	Bucket    string `yaml:"bucket"`
	Prefix    string `yaml:"prefix"`
	AccessKey string `yaml:"access_key"`
	SecretKey string `yaml:"secret_key"`
	PathStyle bool   `yaml:"path_style"`
	Insecure  bool   `yaml:"insecure"`
}

// SFTP is the SFTP target configuration. PrivateKey is a secret field
// (private_key_file) holding an unencrypted OpenSSH or PEM private key.
// HostKey is the SHA256 fingerprint of one of the server's host keys, as
// ssh-keygen -lf prints it. Port 0 means 22.
type SFTP struct {
	Host       string `yaml:"host"`
	Port       int    `yaml:"port"`
	User       string `yaml:"user"`
	Path       string `yaml:"path"`
	PrivateKey string `yaml:"private_key"`
	HostKey    string `yaml:"host_key"`
}

// Policy is a backup policy. Notifications lists the ids of the channels its
// jobs' events go to.
type Policy struct {
	ID            string    `yaml:"id"`
	Name          string    `yaml:"name"`
	Schedule      string    `yaml:"schedule"`
	Default       bool      `yaml:"default"`
	Targets       []string  `yaml:"targets"`
	Retention     Retention `yaml:"retention"`
	Notifications []string  `yaml:"notifications"`
}

// Retention is the keep-N retention of a policy.
type Retention struct {
	KeepLast    int `yaml:"keep_last"`
	KeepDaily   int `yaml:"keep_daily"`
	KeepWeekly  int `yaml:"keep_weekly"`
	KeepMonthly int `yaml:"keep_monthly"`
}

// Encryption configures archive encryption. Agents lists extra recipients
// per agent: a hub encrypts that agent's archives to them as well as to the
// hub key and Recipients.
type Encryption struct {
	Recipients     []string    `yaml:"recipients"`
	KeepPrivateKey *bool       `yaml:"keep_private_key"`
	Agents         []AgentKeys `yaml:"agents"`
}

// AgentKeys are the extra recipients of the agent named Name, matched to
// the agent's name as shown in the hub.
type AgentKeys struct {
	Name       string   `yaml:"name"`
	Recipients []string `yaml:"recipients"`
}

// User is a bootstrap user. Role is admin or viewer; Password is a secret
// field (password_file).
type User struct {
	Username string `yaml:"username"`
	Role     string `yaml:"role"`
	Password string `yaml:"password"`
}

// Credential is a database login referenced by the label
// hortix.db.credential: <id>. Password is a secret field (password_file).
//
// Jobs are the hortix.job names a standalone agent hands the credential
// to; a container of any other job that names it gets nothing, and a
// credential without jobs serves no job. A hub ignores Jobs: there an
// admin releases a credential per host and job.
type Credential struct {
	ID       string   `yaml:"id"`
	User     string   `yaml:"user"`
	Password string   `yaml:"password"`
	Jobs     []string `yaml:"jobs"`
}

// Notification channel types.
const (
	ChannelEmail   = "email"
	ChannelWebhook = "webhook"
)

// E-mail connection security: SecurityStartTLS requires STARTTLS,
// SecurityTLS is implicit TLS and SecurityNone is plain text.
const (
	SecurityStartTLS = "starttls"
	SecurityTLS      = "tls"
	SecurityNone     = "none"
)

// Notification languages; LanguageEN is the default.
const (
	LanguageEN = "en"
	LanguageDE = "de"
)

// The event kinds a channel can subscribe to. EventTest, the send-test
// button's kind, always reaches the tested channel and cannot be subscribed.
const (
	EventRunFailed       = "run_failed"
	EventRunMissed       = "run_missed"
	EventRunRecovered    = "run_recovered"
	EventAgentOffline    = "agent_offline"
	EventAgentOnline     = "agent_online"
	EventRestoreFinished = "restore_finished"
	EventRestoreFailed   = "restore_failed"
	EventTest            = "test"
)

// ChannelEvents returns every event kind a channel can subscribe to, in a
// fixed order.
func ChannelEvents() []string {
	return []string{EventRunFailed, EventRunMissed, EventRunRecovered, EventAgentOffline, EventAgentOnline,
		EventRestoreFinished, EventRestoreFailed}
}

// Channel is a notification channel of type email or webhook; the block that
// matches the type configures it, and the other one is ignored. Language
// (en or de, default en) picks the message texts. Events limits the channel
// to some event kinds; empty means every kind.
type Channel struct {
	ID       string   `yaml:"id"`
	Name     string   `yaml:"name"`
	Type     string   `yaml:"type"`
	Language string   `yaml:"language"`
	Events   []string `yaml:"events"`
	Email    *Email   `yaml:"email"`
	Webhook  *Webhook `yaml:"webhook"`
}

// Email is an e-mail channel's SMTP configuration. Security is starttls (the
// default), tls or none; Port 0 picks the security's default port. Password
// is a secret field (password_file) and is required with a Username.
type Email struct {
	Host     string   `yaml:"host"`
	Port     int      `yaml:"port"`
	Security string   `yaml:"security"`
	Username string   `yaml:"username"`
	Password string   `yaml:"password"`
	From     string   `yaml:"from"`
	To       []string `yaml:"to"`
}

// Webhook is a webhook channel's configuration. SigningSecret is an optional
// secret field (signing_secret_file) that the payload is signed with.
type Webhook struct {
	URL           string `yaml:"url"`
	SigningSecret string `yaml:"signing_secret"`
}
