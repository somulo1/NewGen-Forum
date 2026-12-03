package config

import (
	"crypto/ed25519"
	"encoding/base64"
	"strings"
	"testing"
	"time"
)

func good(t *testing.T) {
	pub, _, _ := ed25519.GenerateKey(nil)
	for k, v := range map[string]string{
		"CC_DATABASE_URL": "postgres://app@db/cc", "CC_MIGRATE_URL": "postgres://owner@db/cc",
		"CC_HUB_PUBLIC_KEY": base64.StdEncoding.EncodeToString(pub), "CC_INTERNAL_TOKEN": strings.Repeat("t", 32),
		"CC_SIP_SECRET": strings.Repeat("s", 32), "CC_KEK": base64.StdEncoding.EncodeToString(make([]byte, 32)),
		"CC_ARI_NODES": "a|http://10.0.0.1:8088/|ari|0123456789abcdef", "CC_SIP_CRED_TTL": "2h", "CC_MAX_DEVICES": "3",
		"CC_HUB_ORIGINS": "https://hub.example, https://app.example",
	} {
		t.Setenv(k, v)
	}
}

func TestLoadReadsAValidConfig(t *testing.T) {
	good(t)
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.Prod() || c.SIPCredTTL != 2*time.Hour || c.MaxDevices != 3 || c.CallClaimTT != time.Minute || len(c.Origins) != 2 ||
		len(c.KEK) != 32 || len(c.Nodes) != 1 || c.Nodes[0].URL != "http://10.0.0.1:8088" || c.RecordingsDir != "recordings" {
		t.Fatalf("config: %+v", c)
	}
}

func TestLoadRejectsMissingAndBadSettings(t *testing.T) {
	cases := map[string]map[string]string{
		"CC_KEK":            {"CC_KEK": "c2hvcnQ="},
		"CC_HUB_PUBLIC_KEY": {"CC_HUB_PUBLIC_KEY": "nope"},
		"CC_SIP_CRED_TTL":   {"CC_SIP_CRED_TTL": "-1s"},
		"CC_MAX_DEVICES":    {"CC_MAX_DEVICES": "many"},
		"CC_ARI_NODES":      {"CC_ARI_NODES": "a|ftp://x|ari|0123456789abcdef"},
		"each node":         {"CC_ARI_NODES": "a|http://x|ari|short"},
		"wss://":            {"CC_SIP_WSS_URL": "ws://sip.example"},
		"only in":           {"CC_SIP_WSS_URL": "http://127.0.0.1:5066"},
		"CC_HUB_RING_TOKEN": {"CC_HUB_RING_URL": "http://hub/v1/pbx/ring", "CC_HUB_RING_TOKEN": "short"},
		"CC_INTERNAL_TOKEN": {"CC_INTERNAL_TOKEN": "short"},
	}
	for want, set := range cases {
		t.Run(want, func(t *testing.T) {
			good(t)
			for k, v := range set {
				t.Setenv(k, v)
			}
			if _, err := Load(); err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("want an error about %s, got %v", want, err)
			}
		})
	}
}

func TestProductionRequiresEncryptionEverywhere(t *testing.T) {
	good(t)
	t.Setenv("CC_ENV", "prod")
	t.Setenv("CC_HUB_ORIGINS", "")
	t.Setenv("CC_KAMAILIO_RPC", "http://10.0.0.2:5060/RPC")
	t.Setenv("CC_HUB_RING_URL", "http://hub/v1/pbx/ring")
	t.Setenv("CC_HUB_RING_TOKEN", strings.Repeat("r", 32))
	t.Setenv("CC_TURN_URLS", "turns:turn.example:443")
	t.Setenv("CC_SIP_WSS_URL", "ws://127.0.0.1:5066")
	_, err := Load()
	for _, want := range []string{"CC_HUB_ORIGINS", "must use https in production", "CC_TLS_CERT", "CC_KAMAILIO_RPC", "CC_HUB_RING_URL", "CC_TURN_SECRET", "CC_SIP_WSS_URL"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("want an error about %s, got %v", want, err)
		}
	}
}
