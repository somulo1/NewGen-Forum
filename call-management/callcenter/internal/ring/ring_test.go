package ring

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestRingPostsToHubWithTheToken(t *testing.T) {
	got := make(chan message, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Ring-Token") != "tok" {
			w.WriteHeader(403)
			return
		}
		var m message
		_ = json.NewDecoder(r.Body).Decode(&m)
		got <- m
		w.WriteHeader(202)
	}))
	defer srv.Close()
	n := New(srv.URL, "tok", srv.Client())
	org, person, call := uuid.New(), uuid.New(), uuid.New()
	n.Ring(org, person, call, "+254700000001")
	select {
	case m := <-got:
		if m.Org != org || m.Person != person || m.Call != call || m.From != "+254700000001" {
			t.Fatalf("message %+v", m)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("hub was not called")
	}
	if err := New(srv.URL, "wrong", srv.Client()).send(message{}); err == nil || err.Error() != "hub answered Forbidden" {
		t.Fatalf("refusal: %v", err)
	}
}

func TestRingIsOffWithoutSettingsAndSkipsWhenBusy(t *testing.T) {
	var off *Notifier
	if New("", "tok", nil) != nil || New("https://hub", "", nil) != nil {
		t.Fatal("a ringer needs a URL and a token")
	}
	off.Ring(uuid.New(), uuid.New(), uuid.New(), "") // no-op, no panic
	block := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-block }))
	defer srv.Close()
	defer close(block)
	n := New(srv.URL, "tok", srv.Client())
	for i := 0; i < inFlight+5; i++ {
		n.Ring(uuid.New(), uuid.New(), uuid.New(), "")
	}
	if len(n.slots) != inFlight {
		t.Fatalf("in flight: %d", len(n.slots))
	}
}
