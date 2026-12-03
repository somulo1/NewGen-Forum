package live

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/coder/websocket"

	"callcenter/internal/auth"
)

const (
	authWait   = 5 * time.Second
	sendBuffer = 64
	maxInbound = 8 << 10
)

// A screen authenticates with its first message {"type":"auth","token":"…"} (never in the URL, which ends up in logs),
// and sends a fresh token the same way before the old one expires; otherwise the connection is closed.
type conn struct {
	mu  sync.Mutex
	p   *auth.Principal
	out chan []byte
}

func (c *conn) principal() *auth.Principal {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.p
}

func (c *conn) send(b []byte) {
	select {
	case c.out <- b:
	default: // too slow: the screen reconnects and reloads
		c.mu.Lock()
		c.p = nil
		c.mu.Unlock()
	}
}

// Handler serves /v1/live. origins are the Hub web origins allowed to connect.
func (h *Hub) Handler(origins []string) http.HandlerFunc {
	var hosts []string
	for _, o := range origins {
		if u, err := url.Parse(o); err == nil && u.Host != "" {
			hosts = append(hosts, u.Host)
		}
	}
	return func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{OriginPatterns: hosts})
		if err != nil {
			return
		}
		ws.SetReadLimit(maxInbound)
		h.serve(r.Context(), ws)
	}
}

type inbound struct {
	Type  string `json:"type"`
	Token string `json:"token"`
}

func (h *Hub) serve(ctx context.Context, ws *websocket.Conn) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	first, err := h.readAuth(ctx, ws, authWait)
	if err != nil {
		ws.Close(4001, "sign in again")
		return
	}
	c := &conn{p: first, out: make(chan []byte, sendBuffer)}
	h.add(first.Org, c)
	defer h.remove(first.Org, c)
	go h.reader(ctx, cancel, ws, c)
	ready, _ := json.Marshal(Event{Type: "ready", Data: map[string]any{"person": first.Person}})
	c.out <- ready
	tick := time.NewTicker(15 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			ws.Close(websocket.StatusNormalClosure, "")
			return
		case b := <-c.out:
			wctx, wcancel := context.WithTimeout(ctx, 10*time.Second)
			err := ws.Write(wctx, websocket.MessageText, b)
			wcancel()
			if err != nil {
				return
			}
		case <-tick.C:
			p := c.principal()
			if p == nil || time.Now().After(p.Expires) {
				ws.Close(4001, "sign in again")
				return
			}
		}
	}
}

// reader accepts fresh tokens for the same person and organisation; anything else ends the connection.
func (h *Hub) reader(ctx context.Context, cancel context.CancelFunc, ws *websocket.Conn, c *conn) {
	defer cancel()
	for {
		p, err := h.readAuth(ctx, ws, 0)
		if err != nil {
			return
		}
		cur := c.principal()
		if cur == nil || p.Person != cur.Person || p.Org != cur.Org {
			return
		}
		c.mu.Lock()
		c.p = p
		c.mu.Unlock()
	}
}

func (h *Hub) readAuth(ctx context.Context, ws *websocket.Conn, wait time.Duration) (*auth.Principal, error) {
	if wait > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, wait)
		defer cancel()
	}
	_, b, err := ws.Read(ctx)
	if err != nil {
		return nil, err
	}
	var m inbound
	if json.Unmarshal(b, &m) != nil || m.Type != "auth" {
		return nil, auth.ErrInvalid
	}
	p, err := h.V.Verify(m.Token)
	if err != nil || !p.Can(auth.Use) {
		return nil, auth.ErrInvalid
	}
	return p, nil
}
