package edge

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestForgetTellsEveryEdgeNode(t *testing.T) {
	dev := uuid.New()
	got := make(chan string, 2)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got <- r.Header.Get("X-Internal-Token") + " " + string(b)
	}))
	defer srv.Close()
	k := &Kamailio{URLs: []string{srv.URL, "http://127.0.0.1:1", "::bad"}, Token: "tok", HTTP: srv.Client()}
	k.Forget(context.Background(), dev)
	if s := <-got; !strings.HasPrefix(s, "tok ") || !strings.Contains(s, `"htable.delete"`) || !strings.Contains(s, dev.String()) {
		t.Fatalf("rpc: %s", s)
	}
}
