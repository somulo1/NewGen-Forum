package ari

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
)

type fakeNode struct {
	mu   sync.Mutex
	seen []string
}

func (f *fakeNode) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if u, p, ok := r.BasicAuth(); !ok || u != "ari" || p != "secret" {
		http.Error(w, "denied", 401)
		return
	}
	body, _ := io.ReadAll(r.Body)
	f.mu.Lock()
	f.seen = append(f.seen, r.Method+" "+r.URL.Path+"?"+r.URL.RawQuery+" "+string(body))
	f.mu.Unlock()
	switch {
	case r.URL.Path == "/ari/events":
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		ws.Write(r.Context(), websocket.MessageText, []byte(`not json`))
		ws.Write(r.Context(), websocket.MessageText, []byte(`{"type":"StasisStart","args":["inbound"],"channel":{"id":"c1"}}`))
		ws.Close(websocket.StatusNormalClosure, "")
	case strings.Contains(r.URL.Path, "/gone"):
		http.Error(w, "not found", 404)
	case strings.Contains(r.URL.Path, "/broken"):
		http.Error(w, "boom", 500)
	case r.URL.Path == "/ari/channels":
		w.Write([]byte(`[{"id":"c1","state":"Up"}]`))
	case strings.HasSuffix(r.URL.Path, "/file"):
		w.Write([]byte("RIFF"))
	}
}

func (f *fakeNode) has(t *testing.T, want string) {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, s := range f.seen {
		if strings.Contains(s, want) {
			return
		}
	}
	t.Fatalf("no request like %q in %v", want, f.seen)
}

func TestClientSpeaksARI(t *testing.T) {
	node := &fakeNode{}
	srv := httptest.NewServer(node)
	defer srv.Close()
	c := New(srv.URL+"/", "ari", "secret", "callcenter", nil)
	ctx := context.Background()
	steps := []error{
		c.Create(ctx, "c2", "PJSIP/1001@kamailio", "agent", "x"), c.SetVar(ctx, "c2", "HUB_CALL", "1"),
		c.Dial(ctx, "c2", "+254700000000", 30), c.Dial(ctx, "c2", "", 30), c.Answer(ctx, "c2"), c.Ring(ctx, "c2"),
		c.Bridge(ctx, "b1", "c1", "c2"), c.Join(ctx, "b1", "c3"), c.Leave(ctx, "b1", "c3"), c.MOH(ctx, "c2", true),
		c.MOH(ctx, "c2", false), c.Play(ctx, "c2", "pb1", "sound:beep"), c.Record(ctx, "b1", "call-1"),
		c.PutConfig(ctx, "res_pjsip", "endpoint", "org-1", []Field{{"context", "from-org-trunk"}}),
		c.Hangup(ctx, "gone", "normal"), c.DestroyBridge(ctx, "gone"), c.MOH(ctx, "gone", false), c.Leave(ctx, "gone", "c1"),
		c.DeleteConfig(ctx, "res_pjsip", "endpoint", "gone"), c.DeleteStored(ctx, "gone"),
	}
	for i, err := range steps {
		if err != nil {
			t.Fatalf("step %d: %v", i, err)
		}
	}
	node.has(t, "POST /ari/channels/create?app=callcenter&appArgs=agent%2Cx&channelId=c2")
	node.has(t, "POST /ari/bridges/b1/addChannel?channel=c1%2Cc2")
	node.has(t, `PUT /ari/asterisk/config/dynamic/res_pjsip/endpoint/org-1? {"fields":[{"attribute":"context","value":"from-org-trunk"}]}`)
	node.has(t, "POST /ari/bridges/b1/record?format=wav")

	if err := c.Hangup(ctx, "broken", "normal"); err == nil || NotFound(err) || !strings.Contains(err.Error(), "500") {
		t.Fatalf("a failure must come back: %v", err)
	}
	for _, err := range []error{c.DestroyBridge(ctx, "broken"), c.MOH(ctx, "broken", true), c.Leave(ctx, "broken", "c"),
		c.DeleteConfig(ctx, "a", "b", "broken"), c.DeleteStored(ctx, "broken")} {
		if err == nil {
			t.Fatal("a failure was swallowed")
		}
	}
	if chans, err := c.Channels(ctx); err != nil || len(chans) != 1 || chans[0].State != "Up" {
		t.Fatalf("channels: %v %v", chans, err)
	}
	var buf bytes.Buffer
	if err := c.Stored(ctx, "call-1", &buf); err != nil || buf.String() != "RIFF" {
		t.Fatalf("stored: %q %v", buf.String(), err)
	}
	if err := c.Stored(ctx, "gone", &buf); !NotFound(err) {
		t.Fatalf("missing stored recording: %v", err)
	}
	if err := New(srv.URL, "ari", "wrong", "callcenter", nil).Answer(ctx, "c2"); err == nil {
		t.Fatal("bad credentials accepted")
	}
	if err := New("http://127.0.0.1:1", "ari", "secret", "x", nil).Answer(ctx, "c2"); err == nil {
		t.Fatal("an unreachable node succeeded")
	}
}

func TestEventsAreDecodedUntilTheSocketCloses(t *testing.T) {
	srv := httptest.NewServer(&fakeNode{})
	defer srv.Close()
	c := New(srv.URL, "ari", "secret", "callcenter", nil)
	out := make(chan Event, 4)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := c.Events(ctx, out); err == nil {
		t.Fatal("a closed socket must return an error so the caller reconnects")
	}
	if ev := <-out; ev.Type != "StasisStart" || ev.Channel.ID != "c1" || len(out) != 0 {
		t.Fatalf("event: %+v", ev)
	}
	if err := New(srv.URL, "ari", "wrong", "callcenter", nil).Events(ctx, out); err == nil {
		t.Fatal("bad credentials accepted")
	}
}
