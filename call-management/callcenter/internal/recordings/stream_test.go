package recordings

import (
	"bytes"
	"crypto/rand"
	"io"
	"testing"
)

func roundTrip(t *testing.T, size int, writes int) {
	t.Helper()
	key, id := bytes.Repeat([]byte{7}, 32), []byte("recording-id-123")
	plain := make([]byte, size)
	_, _ = rand.Read(plain)
	var file bytes.Buffer
	w, err := NewWriter(&file, key, id)
	if err != nil {
		t.Fatal(err)
	}
	step := max(1, size/writes)
	for i := 0; i < size; i += step {
		if _, err := w.Write(plain[i:min(size, i+step)]); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(file.Bytes(), plain[:min(size, 64)]) && size >= 64 {
		t.Fatal("audio stored in the clear")
	}
	r, err := NewReader(bytes.NewReader(file.Bytes()), key, id)
	if err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(r)
	if err != nil || !bytes.Equal(got, plain) {
		t.Fatalf("size %d: round trip failed (%v, %d bytes back)", size, err, len(got))
	}
}

func TestStreamRoundTrips(t *testing.T) {
	for _, size := range []int{0, 1, chunk - 1, chunk, chunk + 1, 3*chunk + 17} {
		roundTrip(t, size, 1)
		roundTrip(t, size, 7)
	}
}

func TestStreamRefusesTamperingTruncationAndWrongKeys(t *testing.T) {
	key, id := bytes.Repeat([]byte{7}, 32), []byte("recording-id-123")
	var file bytes.Buffer
	w, _ := NewWriter(&file, key, id)
	_, _ = w.Write(make([]byte, 2*chunk+5))
	_ = w.Close()
	whole := file.Bytes()
	read := func(b, k, rid []byte) error {
		r, err := NewReader(bytes.NewReader(b), k, rid)
		if err != nil {
			return err
		}
		_, err = io.ReadAll(r)
		return err
	}
	if err := read(whole, key, id); err != nil {
		t.Fatal(err)
	}
	flipped := bytes.Clone(whole)
	flipped[len(flipped)/2] ^= 1
	cut := whole[:12+chunk+16] // the first chunk alone: it was not sealed as the last
	for name, err := range map[string]error{
		"tampered": read(flipped, key, id), "truncated": read(cut, key, id), "wrong key": read(whole, bytes.Repeat([]byte{8}, 32), id),
		"other recording": read(whole, key, []byte("recording-id-999")), "not ours": read([]byte("RIFF...."), key, id),
	} {
		if err != ErrCorrupt {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := NewWriter(&file, []byte("short"), id); err == nil {
		t.Fatal("a bad key must be refused")
	}
}
