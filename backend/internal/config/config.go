// Package config loads service settings from the environment. Secrets are never defaulted in production.
package config

import (
	"crypto/tls"
	"encoding/base64"
	"fmt"
	"github.com/redis/go-redis/v9"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"hub/internal/blob"
)

type Config struct {
	Env         string // dev | staging | prod
	HTTPAddr    string
	DatabaseURL string // runtime role: DML only, no DDL, subject to row level security
	MigrateURL  string // owner role, used only by cmd/migrate
	RedisAddr   string
	RedisPass   string
	RedisTLS    bool // rediss:// address: connect over TLS

	// Key material. In production these come from a KMS/HSM; here they are 32-byte keys supplied as base64.
	KEK       []byte // key-encryption key: wraps per-organization data keys
	MACKey    []byte // row integrity MAC key (never stored in the database)
	BlindKey  []byte // blind-index key for searchable encrypted fields (email, phone)
	TokenKey  []byte // signs access tokens
	LedgerKey []byte // signs audit ledger checkpoints

	AccessTTL time.Duration
	// RefreshTTL is how long a browser sign-in lasts, counted from signing in and never extended: the website signs everyone out
	// once a week (HUB_WEB_SESSION_TTL)
	RefreshTTL time.Duration
	// PhoneRefreshTTL is how long the phone app's sign-in lasts without being used; every use renews it (HUB_PHONE_SESSION_TTL)
	PhoneRefreshTTL time.Duration
	AllowedOrigins  []string

	CallsURLs   []string // base URLs of the calls microservice instances (a room is pinned to one by hashing its id)
	CallsSecret []byte   // shared secret used to mint call-room tokens
	ScheduleTZ  string   // time zone the calendar's clock times (a meeting at 09:00) are set in (HUB_SCHEDULE_TZ, default Africa/Nairobi)
	RedisOff    bool     // HUB_REDIS=off: no Redis server; an in-memory one inside this process is used (one instance only)
	TurnURLs    []string // TURN relay servers (turn:host:3478?transport=udp, turns:host:443?transport=tcp) so calls work across networks
	TurnUser    string   // a fixed TURN username and password (HUB_TURN_USER/HUB_TURN_PASS), or
	TurnPass    string
	TurnSecret  string // the shared secret of a coturn server (HUB_TURN_SECRET): each call gets short-lived credentials made from it
	// Media servers (LiveKit SFU). Empty: calls fall back to the small peer-to-peer rooms on the calls service.
	SFUNodes     []SFUNode
	CallLimits   CallLimits
	RateRPS      int
	RateAcctMin  int      // requests per minute from one signed-in account (steady ceiling; RateRPS allows short bursts)
	RateIP       int      // requests per minute from one address (everything)
	RateAuthIP   int      // requests per minute from one address to the sign-in, sign-up, reset and invite routes
	Proxies      []string // proxies whose X-Forwarded-For is believed (CIDRs)
	MetricsToken string   // bearer token for /metrics; when empty only loopback may read it
	DocsEnvs     []string // environments (HUB_ENV values) in which /v1/docs is served
	DBGuard      string   // proves to the database that a write comes from the Hub system

	BlobDir string // this server's own disk for encrypted file contents (used when no file server is configured or answers)
	// EmailDomains limits who can sign up and sign in to these email domains (HUB_ALLOWED_EMAIL_DOMAINS, comma separated);
	// empty allows any domain.
	EmailDomains []string
	FileServers  []string // S3-compatible file servers, tried in order: s3://KEY:SECRET@host/bucket?region=..
	MaxUpload    int64    // bytes of ciphertext per file
	// The call management service (call-management/callcenter): its public URL, the Ed25519 seed that signs its passes, and
	// the token it shows when asking Hub to wake a phone for a ringing call.
	PBXURL       string
	PBXSeed      []byte
	PBXRingToken string
}

// SFUNode is one media server (or a load-balanced region of them): its HTTP base URL and the API key pair shared with it.
type SFUNode struct{ URL, Key, Secret string }

// CallLimits are the admission caps for calls. Zero never means "unlimited": a missing value takes the default.
type CallLimits struct {
	Voice      int // people in one voice room
	Video      int // people in one video room
	OpenMic    int // up to this many people everyone may speak; beyond it newcomers join as listeners until the host brings them on stage
	Stage      int // people who may speak at the same time in a big room
	RoomsOrg   int // rooms running at once in one organization
	RoomsTotal int // rooms running at once on this deployment
}

func Load() (*Config, error) {
	loadEnvFile()
	c := &Config{
		Env:             get("HUB_ENV", "dev"),
		HTTPAddr:        get("HUB_HTTP_ADDR", ":8080"),
		DatabaseURL:     get("HUB_DATABASE_URL", "postgres://hub_app:hub_app_dev_pw@127.0.0.1:5433/hub?sslmode=disable"),
		MigrateURL:      get("HUB_MIGRATE_URL", "postgres://hub_owner:hub_owner_dev_pw@127.0.0.1:5433/hub?sslmode=disable"),
		RedisAddr:       get("HUB_REDIS_ADDR", "127.0.0.1:6390"),
		RedisPass:       os.Getenv("HUB_REDIS_PASS"),
		AccessTTL:       dur("HUB_ACCESS_TTL", 15*time.Minute),
		RefreshTTL:      dur("HUB_WEB_SESSION_TTL", 7*24*time.Hour),
		PhoneRefreshTTL: dur("HUB_PHONE_SESSION_TTL", 10*365*24*time.Hour),
		RateRPS:         int(num("HUB_RATE_RPS", 50)),
		MetricsToken:    os.Getenv("HUB_METRICS_TOKEN"),
		RateIP:          int(num("HUB_RATE_IP", 600)),
		RateAcctMin:     int(num("HUB_RATE_ACCT_MIN", 1200)),
		RateAuthIP:      int(num("HUB_RATE_AUTH_IP", 30)),
		DBGuard:         get("HUB_DB_GUARD", "dev-db-guard-token-change-me"),
		BlobDir:         get("HUB_BLOB_DIR", "./data/blobs"),
		MaxUpload:       num("HUB_MAX_UPLOAD", 100<<20),
	}
	if c.Env == "prod" {
		// in production nothing falls back to a development default: a missing setting is a clear error, not a silent attempt
		// to reach a database on this machine
		var missing []string
		for _, k := range []string{"HUB_DB_GUARD", "HUB_DATABASE_URL", "HUB_MIGRATE_URL", "HUB_REDIS_ADDR", "HUB_ALLOWED_ORIGINS", "HUB_KEK", "HUB_MAC_KEY", "HUB_BLIND_KEY", "HUB_TOKEN_KEY", "HUB_LEDGER_KEY", "HUB_CALLS_SECRET"} {
			if k == "HUB_REDIS_ADDR" && strings.EqualFold(strings.TrimSpace(os.Getenv("HUB_REDIS")), "off") {
				continue // no Redis server is used
			}
			if strings.TrimSpace(os.Getenv(k)) == "" {
				missing = append(missing, k)
			}
		}
		if len(missing) > 0 {
			return nil, fmt.Errorf("required in production but not set: %s", strings.Join(missing, ", "))
		}
	}
	c.ScheduleTZ = strings.TrimSpace(os.Getenv("HUB_SCHEDULE_TZ"))
	if c.ScheduleTZ == "" {
		c.ScheduleTZ = "Africa/Nairobi"
	}
	c.RedisOff = strings.EqualFold(strings.TrimSpace(os.Getenv("HUB_REDIS")), "off")
	// HUB_REDIS_ADDR may be host:port or the URL a provider shows (redis://[user:password@]host:port, rediss:// for TLS)
	if strings.Contains(c.RedisAddr, "://") {
		u, err := url.Parse(strings.TrimSpace(c.RedisAddr))
		if err != nil || u.Host == "" {
			return nil, fmt.Errorf("HUB_REDIS_ADDR is not a valid address or redis:// URL")
		}
		c.RedisTLS = u.Scheme == "rediss"
		if u.User != nil {
			if p, ok := u.User.Password(); ok && c.RedisPass == "" {
				c.RedisPass = p
			}
		}
		c.RedisAddr = u.Host
		if u.Port() == "" {
			c.RedisAddr = u.Host + ":6379"
		}
	}
	c.FileServers = strings.FieldsFunc(os.Getenv("HUB_FILE_SERVERS"), func(r rune) bool { return r == ' ' || r == '\n' })
	for _, fs := range c.FileServers {
		if _, err := blob.ParseS3(fs); err != nil {
			return nil, fmt.Errorf("HUB_FILE_SERVERS: %w", err)
		}
	}
	for _, d := range strings.Split(os.Getenv("HUB_ALLOWED_EMAIL_DOMAINS"), ",") {
		if d = strings.ToLower(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(d), "@"))); d != "" {
			c.EmailDomains = append(c.EmailDomains, d)
		}
	}
	c.DocsEnvs = strings.FieldsFunc(strings.ToLower(get("HUB_DOCS_ENVS", "dev,staging,prod")), func(r rune) bool { return r == ',' || r == ' ' })
	c.Proxies = strings.FieldsFunc(get("HUB_TRUSTED_PROXIES", "127.0.0.0/8,::1/128"), func(r rune) bool { return r == ',' || r == ' ' })
	for _, u := range strings.FieldsFunc(os.Getenv("HUB_TURN_URLS"), func(r rune) bool { return r == ',' || r == ' ' || r == '\n' }) {
		c.TurnURLs = append(c.TurnURLs, u)
	}
	c.TurnUser, c.TurnPass, c.TurnSecret = strings.TrimSpace(os.Getenv("HUB_TURN_USER")), strings.TrimSpace(os.Getenv("HUB_TURN_PASS")), strings.TrimSpace(os.Getenv("HUB_TURN_SECRET"))
	c.CallsURLs = strings.Split(get("HUB_CALLS_URL", "http://127.0.0.1:8090"), ",")
	// On Render with no separate calls service named, calls signalling is served by this same service under /calls-signal
	// (a browser cannot reach 127.0.0.1:8090 on the server).
	if os.Getenv("HUB_CALLS_URL") == "" && CallsInProcess() {
		c.CallsURLs = []string{strings.TrimRight(os.Getenv("RENDER_EXTERNAL_URL"), "/") + "/calls-signal"}
	}
	// HUB_SFU_NODES="https://media-eu.example.com|APIKEY|SECRET,https://media-af.example.com|APIKEY|SECRET"
	for _, n := range strings.Split(os.Getenv("HUB_SFU_NODES"), ",") {
		if f := strings.Split(strings.TrimSpace(n), "|"); len(f) == 3 {
			c.SFUNodes = append(c.SFUNodes, SFUNode{URL: strings.TrimRight(f[0], "/"), Key: f[1], Secret: f[2]})
		} else if strings.TrimSpace(n) != "" {
			return nil, fmt.Errorf("HUB_SFU_NODES: each node is url|key|secret")
		}
	}
	if len(c.SFUNodes) == 0 && c.Env != "prod" {
		// development: use the local media server from scripts/dev-media.sh when it is running
		if conn, err := net.DialTimeout("tcp", "127.0.0.1:7880", 300*time.Millisecond); err == nil {
			conn.Close()
			c.SFUNodes = []SFUNode{{URL: "http://127.0.0.1:7880", Key: "hubkey", Secret: "hubsecret-hubsecret-hubsecret-hubsecret"}}
		}
	}
	c.CallLimits = CallLimits{
		Voice: int(num("HUB_CALL_MAX_VOICE", 800)), Video: int(num("HUB_CALL_MAX_VIDEO", 800)),
		OpenMic: int(num("HUB_CALL_OPEN_MIC", 25)), Stage: int(num("HUB_CALL_STAGE", 25)),
		RoomsOrg: int(num("HUB_CALL_ROOMS_ORG", 100)), RoomsTotal: int(num("HUB_CALL_ROOMS_TOTAL", 100000)),
	}
	c.PBXURL = strings.TrimRight(os.Getenv("HUB_PBX_URL"), "/")
	c.PBXRingToken = strings.TrimSpace(os.Getenv("HUB_PBX_RING_TOKEN"))
	c.AllowedOrigins = strings.Split(get("HUB_ALLOWED_ORIGINS", "http://localhost:3000"), ",")
	var err error
	for name, dst := range map[string]*[]byte{"HUB_KEK": &c.KEK, "HUB_MAC_KEY": &c.MACKey, "HUB_BLIND_KEY": &c.BlindKey, "HUB_TOKEN_KEY": &c.TokenKey, "HUB_LEDGER_KEY": &c.LedgerKey, "HUB_CALLS_SECRET": &c.CallsSecret, "HUB_PBX_SIGNING_KEY": &c.PBXSeed} {
		if *dst, err = key(name, c.Env); err != nil {
			return nil, err
		}
	}
	return c, nil
}

// key reads a base64 32-byte key. Dev derives a stable throwaway key so a fresh checkout runs; prod refuses to start without one.
func key(name, env string) ([]byte, error) {
	v := os.Getenv(name)
	if v == "" {
		if env == "prod" {
			return nil, fmt.Errorf("%s is required in production", name)
		}
		b := make([]byte, 32)
		copy(b, []byte("dev-only-"+strings.ToLower(name)+"-0123456789abcdef"))
		return b, nil
	}
	b, err := base64.StdEncoding.DecodeString(v)
	if err != nil || len(b) != 32 {
		return nil, fmt.Errorf("%s must be 32 bytes, base64 encoded", name)
	}
	return b, nil
}

func get(k, d string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return d
}
func num(k string, d int64) int64 {
	if v, err := strconv.ParseInt(os.Getenv(k), 10, 64); err == nil {
		return v
	}
	return d
}
func dur(k string, d time.Duration) time.Duration {
	if v, err := time.ParseDuration(os.Getenv(k)); err == nil {
		return v
	}
	return d
}

// DocsOn reports whether the API reference is served in this environment. HUB_ENV names the environment (dev, staging or prod;
// development, stage and production are accepted too) and HUB_DOCS_ENVS lists the ones that get the reference.
func (c *Config) DocsOn() bool {
	norm := func(e string) string {
		switch strings.ToLower(strings.TrimSpace(e)) {
		case "development", "develop", "local":
			return "dev"
		case "stage":
			return "staging"
		case "production":
			return "prod"
		}
		return strings.ToLower(strings.TrimSpace(e))
	}
	for _, e := range c.DocsEnvs {
		if norm(e) == norm(c.Env) {
			return true
		}
	}
	return false
}

// RedisClientOptions are the connection settings every Redis client in Hub uses, so the address form and TLS apply everywhere.
func (c *Config) RedisClientOptions(poolSize ...int) *redis.Options {
	o := &redis.Options{Addr: c.RedisAddr, Password: c.RedisPass}
	if len(poolSize) > 0 {
		o.PoolSize = poolSize[0]
	}
	if c.RedisTLS {
		o.TLSConfig = &tls.Config{MinVersion: tls.VersionTLS12, ServerName: strings.Split(c.RedisAddr, ":")[0]}
	}
	return o
}

// CallsInProcess says whether this process also serves the calls signalling service: when asked for (HUB_WITH_CALLS=on), or on
// Render when no separate calls service is named (HUB_CALLS_URL) and HUB_WITH_CALLS is not off.
func CallsInProcess() bool {
	switch strings.ToLower(os.Getenv("HUB_WITH_CALLS")) {
	case "on":
		return true
	case "off":
		return false
	}
	return os.Getenv("HUB_CALLS_URL") == "" && os.Getenv("RENDER_EXTERNAL_URL") != ""
}
