// Package config reads the service settings from the environment. In production every secret is required and every
// address that devices or Hub use must be encrypted (https/wss).
package config

import (
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"callcenter/internal/tlsconf"
)

// Node is one Asterisk server the service controls through ARI.
type Node struct {
	Name, URL, User, Pass string
}

type Config struct {
	Env          string
	HTTPAddr     string // public API (Hub and devices)
	InternalAddr string // private: Kamailio checks, operator API, metrics
	DatabaseURL  string // application role (row-level security applies)
	MigrateURL   string // owner role: migrations and partition upkeep
	RedisURL     string

	HubKey     ed25519.PublicKey // verifies the short-lived tokens Hub issues
	Origins    []string          // Hub web origins allowed to call the API
	InternalTk string            // shared with Kamailio and operators for the private listener

	SIPSecret     []byte // HMAC secret shared with Kamailio (auth_ephemeral)
	SIPBaseDomain string // organisations get <slug>.<base>
	SIPWSS        string // wss:// address devices register to
	SIPCredTTL    time.Duration
	TurnURLs      []string
	TurnSecret    []byte
	KamailioRPC   []string      // private JSON-RPC addresses of the Kamailio nodes
	Private       tlsconf.Files // private-network certificate, key and CA (mutual TLS with Kamailio, Asterisk, operators)

	ARIApp      string
	Nodes       []Node
	EdgeTrunk   string // the Asterisk endpoint that reaches Kamailio
	MaxDevices  int
	CallClaimTT time.Duration // how long an approved outbound call waits for the device's INVITE

	KEK           []byte // wraps each organisation's recording key and seals carrier passwords
	RecordingsDir string // where encrypted recordings are kept
	VoiceURL      string // the voice that reads the phone menus (deploy/voice); empty: no phone menus
	MediaAddr     string // private: where Asterisk fetches the menus' spoken prompts
	MediaURL      string // that address as Asterisk reaches it
	HubRingURL    string // Hub's endpoint that pushes a ringing call to the person's phone
	HubRingToken  string
}

func Load() (*Config, error) {
	c := &Config{
		Env:           env("CC_ENV", "dev"),
		HTTPAddr:      env("CC_HTTP_ADDR", ":8090"),
		InternalAddr:  env("CC_INTERNAL_ADDR", "127.0.0.1:8091"),
		DatabaseURL:   os.Getenv("CC_DATABASE_URL"),
		MigrateURL:    os.Getenv("CC_MIGRATE_URL"),
		RedisURL:      env("CC_REDIS_URL", "redis://127.0.0.1:6379/0"),
		InternalTk:    os.Getenv("CC_INTERNAL_TOKEN"),
		SIPBaseDomain: strings.ToLower(env("CC_SIP_BASE_DOMAIN", "sip.localhost")),
		SIPWSS:        env("CC_SIP_WSS_URL", "wss://sip.localhost"),
		ARIApp:        env("CC_ARI_APP", "callcenter"),
		EdgeTrunk:     env("CC_EDGE_ENDPOINT", "kamailio"),
		Origins:       list(os.Getenv("CC_HUB_ORIGINS")),
		TurnURLs:      list(os.Getenv("CC_TURN_URLS")),
		KamailioRPC:   list(os.Getenv("CC_KAMAILIO_RPC")),
		Private:       tlsconf.Files{Cert: os.Getenv("CC_TLS_CERT"), Key: os.Getenv("CC_TLS_KEY"), CA: os.Getenv("CC_TLS_CA")},
		RecordingsDir: env("CC_RECORDINGS_DIR", "recordings"),
		VoiceURL:      strings.TrimRight(os.Getenv("CC_VOICE_URL"), "/"),
		MediaAddr:     env("CC_MEDIA_ADDR", "127.0.0.1:8098"),
		HubRingURL:    os.Getenv("CC_HUB_RING_URL"),
		HubRingToken:  os.Getenv("CC_HUB_RING_TOKEN"),
	}
	var errs []error
	c.SIPCredTTL = dur("CC_SIP_CRED_TTL", 12*time.Hour, &errs)
	c.CallClaimTT = dur("CC_CALL_CLAIM_TTL", 60*time.Second, &errs)
	c.MaxDevices = num("CC_MAX_DEVICES", 5, &errs)
	c.SIPSecret = []byte(os.Getenv("CC_SIP_SECRET"))
	c.TurnSecret = []byte(os.Getenv("CC_TURN_SECRET"))
	if k := os.Getenv("CC_HUB_PUBLIC_KEY"); k != "" {
		b, err := base64.StdEncoding.DecodeString(k)
		if err != nil || len(b) != ed25519.PublicKeySize {
			errs = append(errs, errors.New("CC_HUB_PUBLIC_KEY must be a base64 Ed25519 public key"))
		}
		c.HubKey = b
	}
	if k, err := base64.StdEncoding.DecodeString(os.Getenv("CC_KEK")); err == nil && len(k) == 32 {
		c.KEK = k
	}
	nodes, err := parseNodes(os.Getenv("CC_ARI_NODES"))
	if err != nil {
		errs = append(errs, err)
	}
	c.Nodes = nodes
	c.MediaURL = strings.TrimRight(env("CC_MEDIA_URL", "http://"+c.MediaAddr), "/")
	errs = append(errs, c.check()...)
	return c, errors.Join(errs...)
}

func (c *Config) Prod() bool { return c.Env == "prod" }

func (c *Config) check() []error {
	var errs []error
	need := map[string]bool{
		"CC_DATABASE_URL": c.DatabaseURL != "", "CC_MIGRATE_URL": c.MigrateURL != "", "CC_HUB_PUBLIC_KEY": len(c.HubKey) > 0,
		"CC_INTERNAL_TOKEN (32+ chars)": len(c.InternalTk) >= 32, "CC_SIP_SECRET (32+ bytes)": len(c.SIPSecret) >= 32,
		"CC_KEK (base64 of 32 bytes)": len(c.KEK) == 32,
	}
	for name, ok := range need {
		if !ok {
			errs = append(errs, fmt.Errorf("%s is required", name))
		}
	}
	if c.HubRingURL != "" && len(c.HubRingToken) < 32 {
		errs = append(errs, errors.New("CC_HUB_RING_TOKEN (32+ chars) is required with CC_HUB_RING_URL"))
	}
	if !strings.HasPrefix(c.SIPWSS, "wss://") && (c.Prod() || !strings.HasPrefix(c.SIPWSS, "ws://127.0.0.1:")) {
		errs = append(errs, errors.New("CC_SIP_WSS_URL must be wss:// (ws://127.0.0.1 only in development)"))
	}
	if c.Prod() {
		if len(c.Origins) == 0 {
			errs = append(errs, errors.New("CC_HUB_ORIGINS is required in production"))
		}
		for _, n := range c.Nodes {
			if !strings.HasPrefix(n.URL, "https://") {
				errs = append(errs, fmt.Errorf("ARI node %s must use https in production", n.Name))
			}
		}
		if !c.Private.Set() {
			errs = append(errs, errors.New("CC_TLS_CERT, CC_TLS_KEY and CC_TLS_CA are required in production (private network TLS)"))
		}
		for _, u := range c.KamailioRPC {
			if !strings.HasPrefix(u, "https://") {
				errs = append(errs, errors.New("CC_KAMAILIO_RPC must use https in production"))
			}
		}
		if c.HubRingURL != "" && !strings.HasPrefix(c.HubRingURL, "https://") {
			errs = append(errs, errors.New("CC_HUB_RING_URL must use https in production"))
		}
		if len(c.TurnURLs) > 0 && len(c.TurnSecret) < 32 {
			errs = append(errs, errors.New("CC_TURN_SECRET (32+ bytes) is required when CC_TURN_URLS is set"))
		}
	}
	return errs
}

// parseNodes reads "name|https://host:8089|user|pass,name2|...".
func parseNodes(s string) ([]Node, error) {
	var out []Node
	for _, part := range list(s) {
		f := strings.Split(part, "|")
		if len(f) != 4 || f[0] == "" || f[2] == "" || len(f[3]) < 16 {
			return nil, errors.New("CC_ARI_NODES: each node is name|url|user|password (password 16+ chars)")
		}
		u, err := url.Parse(f[1])
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
			return nil, fmt.Errorf("CC_ARI_NODES: bad url for %s", f[0])
		}
		out = append(out, Node{Name: f[0], URL: strings.TrimRight(f[1], "/"), User: f[2], Pass: f[3]})
	}
	return out, nil
}

func env(k, d string) string {
	if v := strings.TrimSpace(os.Getenv(k)); v != "" {
		return v
	}
	return d
}

func list(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' || r == '\n' })
}

func dur(k string, d time.Duration, errs *[]error) time.Duration {
	v := os.Getenv(k)
	if v == "" {
		return d
	}
	t, err := time.ParseDuration(v)
	if err != nil || t <= 0 {
		*errs = append(*errs, fmt.Errorf("%s: not a duration", k))
		return d
	}
	return t
}

func num(k string, d int, errs *[]error) int {
	v := os.Getenv(k)
	if v == "" {
		return d
	}
	n, err := strconv.Atoi(v)
	if err != nil || n <= 0 {
		*errs = append(*errs, fmt.Errorf("%s: not a positive number", k))
		return d
	}
	return n
}
