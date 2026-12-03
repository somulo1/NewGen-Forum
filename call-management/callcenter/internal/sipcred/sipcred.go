// Package sipcred makes the time-limited SIP and TURN credentials a device uses. Nothing is stored: the edge (Kamailio's
// auth_ephemeral, coturn's use-auth-secret) recomputes the password from the username and the shared secret, and the
// username carries its own expiry, so a leaked credential dies on its own.
package sipcred

import (
	"crypto/hmac"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
)

type Cred struct {
	Username string    `json:"username"`
	Password string    `json:"password"`
	Expires  time.Time `json:"expires_at"`
}

// SIP makes the device's credentials: username "<expiry>:<device id>", password base64(HMAC-SHA256(secret, username)).
// Kamailio must use auth_ephemeral with sha_algorithm=1 (SHA-256) and username_format=1.
func SIP(secret []byte, device uuid.UUID, ttl time.Duration, now time.Time) Cred {
	exp := now.Add(ttl).Truncate(time.Second)
	user := strconv.FormatInt(exp.Unix(), 10) + ":" + device.String()
	m := hmac.New(sha256.New, secret)
	m.Write([]byte(user))
	return Cred{Username: user, Password: base64.StdEncoding.EncodeToString(m.Sum(nil)), Expires: exp}
}

// TURN makes coturn REST credentials (coturn computes HMAC-SHA1; that is coturn's fixed scheme, not our choice).
func TURN(secret []byte, device uuid.UUID, ttl time.Duration, now time.Time) Cred {
	exp := now.Add(ttl).Truncate(time.Second)
	user := strconv.FormatInt(exp.Unix(), 10) + ":" + device.String()
	m := hmac.New(sha1.New, secret)
	m.Write([]byte(user))
	return Cred{Username: user, Password: base64.StdEncoding.EncodeToString(m.Sum(nil)), Expires: exp}
}

var ErrBadUser = errors.New("sipcred: bad username")

// Device reads the device id and expiry back out of a SIP username (the edge has already checked the password).
func Device(username string, now time.Time) (uuid.UUID, error) {
	exp, id, ok := strings.Cut(username, ":")
	if !ok {
		return uuid.Nil, ErrBadUser
	}
	n, err := strconv.ParseInt(exp, 10, 64)
	if err != nil || time.Unix(n, 0).Before(now) {
		return uuid.Nil, ErrBadUser
	}
	d, err := uuid.Parse(id)
	if err != nil {
		return uuid.Nil, ErrBadUser
	}
	return d, nil
}
