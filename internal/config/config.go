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

// Policy is a backup policy.
type Policy struct {
	ID        string    `yaml:"id"`
	Name      string    `yaml:"name"`
	Schedule  string    `yaml:"schedule"`
	Default   bool      `yaml:"default"`
	Targets   []string  `yaml:"targets"`
	Retention Retention `yaml:"retention"`
}

// Retention is the keep-N retention of a policy.
type Retention struct {
	KeepLast    int `yaml:"keep_last"`
	KeepDaily   int `yaml:"keep_daily"`
	KeepWeekly  int `yaml:"keep_weekly"`
	KeepMonthly int `yaml:"keep_monthly"`
}

// Encryption configures archive encryption.
type Encryption struct {
	Recipients     []string `yaml:"recipients"`
	KeepPrivateKey *bool    `yaml:"keep_private_key"`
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
type Credential struct {
	ID       string `yaml:"id"`
	User     string `yaml:"user"`
	Password string `yaml:"password"`
}
