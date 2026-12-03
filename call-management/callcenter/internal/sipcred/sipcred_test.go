package sipcred

import (
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base64"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestCredentialsCarryTheirOwnExpiry(t *testing.T) {
	now, dev, secret := time.Now(), uuid.New(), []byte("shared-secret-of-at-least-32-bytes!")
	sip := SIP(secret, dev, time.Hour, now)
	if got, err := Device(sip.Username, now); err != nil || got != dev {
		t.Fatalf("device: %v %v", got, err)
	}
	if _, err := Device(sip.Username, now.Add(2*time.Hour)); err != ErrBadUser {
		t.Fatal("an expired username was accepted")
	}
	for _, bad := range []string{"nocolon", "x:" + dev.String(), "99999999999:not-a-uuid"} {
		if _, err := Device(bad, now); err != ErrBadUser {
			t.Fatalf("%s accepted", bad)
		}
	}
	turn := TURN(secret, dev, time.Hour, now)
	m := hmac.New(sha1.New, secret)
	m.Write([]byte(turn.Username))
	if turn.Password != base64.StdEncoding.EncodeToString(m.Sum(nil)) || turn.Username != sip.Username || turn.Password == sip.Password {
		t.Fatalf("turn: %+v", turn)
	}
}
