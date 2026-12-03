package seal

import (
	"bytes"
	"testing"
)

func TestSealOpensOnlyWithTheSameKeyAndContext(t *testing.T) {
	key := bytes.Repeat([]byte{1}, 32)
	s, err := Seal(key, []byte("carrier password"), "trunk-password:a")
	if err != nil || bytes.Contains(s, []byte("carrier password")) {
		t.Fatalf("sealed: %v", err)
	}
	if p, err := Open(key, s, "trunk-password:a"); err != nil || string(p) != "carrier password" {
		t.Fatalf("open: %q %v", p, err)
	}
	for _, bad := range []func() error{
		func() error { _, err := Open(key, s, "trunk-password:b"); return err },
		func() error { _, err := Open(bytes.Repeat([]byte{2}, 32), s, "trunk-password:a"); return err },
		func() error { _, err := Open(key, s[:10], "trunk-password:a"); return err },
	} {
		if bad() != ErrOpen {
			t.Fatal("a wrong key, context or short value must not open")
		}
	}
	if _, err := Seal([]byte("short"), nil, ""); err == nil {
		t.Fatal("a bad key must be refused")
	}
	if _, err := Open([]byte("short"), s, ""); err == nil {
		t.Fatal("a bad key must be refused")
	}
}
