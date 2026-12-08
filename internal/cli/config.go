package cli

import (
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/noixdev/hortix/internal/buildinfo"
	"github.com/noixdev/hortix/internal/target"
)

const defaultDataDir = "/var/lib/hortix"

// S3Config is the S3 target configuration read from HORTIX_S3_*.
type S3Config struct {
	Endpoint, Region, Bucket, Prefix, AccessKey, SecretKey string
	PathStyle, Insecure                                    bool
}

// Config is the process configuration derived from the environment. The
// S3 secret key must never be printed, logged or put into an error.
type Config struct {
	S3          S3Config
	DataDir     string
	AgentID     string
	AgentName   string
	HelperImage string
}

// ScratchDir is where archives are built.
func (c Config) ScratchDir() string { return filepath.Join(c.DataDir, "scratch") }

// loadConfig reads the environment. createAgentID says whether a missing agent
// id may be generated and persisted (backup, restore) or is an error
// (read-only commands).
func loadConfig(d Deps, createAgentID bool) (Config, error) {
	get := d.Getenv
	c := Config{
		DataDir:     get("HORTIX_DATA_DIR"),
		AgentID:     get("HORTIX_AGENT_ID"),
		AgentName:   get("HORTIX_AGENT_NAME"),
		HelperImage: get("HORTIX_HELPER_IMAGE"),
		S3: S3Config{
			Endpoint:  get("HORTIX_S3_ENDPOINT"),
			Region:    get("HORTIX_S3_REGION"),
			Bucket:    get("HORTIX_S3_BUCKET"),
			Prefix:    get("HORTIX_S3_PREFIX"),
			AccessKey: get("HORTIX_S3_ACCESS_KEY"),
			SecretKey: get("HORTIX_S3_SECRET_KEY"),
		},
	}
	var err error
	if c.S3.PathStyle, err = envBool(get, "HORTIX_S3_PATH_STYLE"); err != nil {
		return Config{}, err
	}
	if c.S3.Insecure, err = envBool(get, "HORTIX_S3_INSECURE"); err != nil {
		return Config{}, err
	}
	if c.DataDir == "" {
		c.DataDir = defaultDataDir
	}
	if c.HelperImage == "" {
		c.HelperImage = "noixdev/hortix:" + buildinfo.Version
	}
	if c.S3.Endpoint != "" {
		var missing []string
		for _, kv := range []struct{ name, val string }{
			{"HORTIX_S3_BUCKET", c.S3.Bucket},
			{"HORTIX_S3_ACCESS_KEY", c.S3.AccessKey},
			{"HORTIX_S3_SECRET_KEY", c.S3.SecretKey},
		} {
			if kv.val == "" {
				missing = append(missing, kv.name)
			}
		}
		if len(missing) > 0 {
			return Config{}, fmt.Errorf("HORTIX_S3_ENDPOINT is set but %s is missing", strings.Join(missing, ", "))
		}
	}
	if c.AgentID == "" {
		if c.AgentID, err = persistedAgentID(c.DataDir, createAgentID); err != nil {
			return Config{}, err
		}
	}
	if c.AgentName == "" {
		if c.AgentName, err = d.Hostname(); err != nil {
			return Config{}, fmt.Errorf("determine agent name (set HORTIX_AGENT_NAME): %w", err)
		}
	}
	return c, nil
}

func envBool(get func(string) string, name string) (bool, error) {
	v := get(name)
	if v == "" {
		return false, nil
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		return false, usagef("invalid value for %s: %q is not a boolean", name, v)
	}
	return b, nil
}

// persistedAgentID reads <dataDir>/agent-id; with create it generates a random
// UUID when the file is absent.
func persistedAgentID(dataDir string, create bool) (string, error) {
	path := filepath.Join(dataDir, "agent-id")
	if b, err := os.ReadFile(path); err == nil { //nolint:gosec // path derived from configuration
		if id := strings.TrimSpace(string(b)); id != "" {
			return id, nil
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("read agent id: %w", err)
	}
	if !create {
		return "", errors.New("no agent id on this host yet; run a backup first or set HORTIX_AGENT_ID")
	}
	id, err := newUUID()
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return "", fmt.Errorf("create data dir: %w", err)
	}
	if err := os.WriteFile(path, []byte(id+"\n"), 0o600); err != nil {
		return "", fmt.Errorf("write agent id: %w", err)
	}
	return id, nil
}

func newUUID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("generate agent id: %w", err)
	}
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:]), nil
}

// s3Targets is the production Deps.Targets: one S3 target when an endpoint
// is configured, none otherwise.
func s3Targets(c Config) ([]target.Target, error) {
	if c.S3.Endpoint == "" {
		return nil, nil
	}
	t, err := target.NewS3(target.S3Config{
		Name: "s3", Endpoint: c.S3.Endpoint, Region: c.S3.Region, Bucket: c.S3.Bucket,
		Prefix: c.S3.Prefix, AccessKey: c.S3.AccessKey, SecretKey: c.S3.SecretKey,
		PathStyle: c.S3.PathStyle, Insecure: c.S3.Insecure,
	})
	if err != nil {
		return nil, err
	}
	return []target.Target{t}, nil
}
