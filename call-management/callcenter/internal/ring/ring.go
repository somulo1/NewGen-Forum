// Package ring wakes a person's phone when a call rings their extension: it asks Hub to send an urgent push, and the phone,
// once awake, registers and receives the call that Kamailio held for it (tsilo). Pushes are best effort and never delay a call.
package ring

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"time"

	"github.com/google/uuid"
)

const (
	sendWithin = 3 * time.Second
	inFlight   = 64
)

type Notifier struct {
	URL    string // Hub's ring endpoint
	Token  string
	Client *http.Client
	slots  chan struct{}
}

func New(url, token string, client *http.Client) *Notifier {
	if url == "" || token == "" {
		return nil
	}
	return &Notifier{URL: url, Token: token, Client: client, slots: make(chan struct{}, inFlight)}
}

type message struct {
	Org    uuid.UUID `json:"org"`
	Person uuid.UUID `json:"person"`
	Call   uuid.UUID `json:"call"`
	From   string    `json:"from"`
}

// Ring sends the push in the background; when too many are already on their way it is skipped (the open app still rings).
func (n *Notifier) Ring(org, person, call uuid.UUID, from string) {
	if n == nil {
		return
	}
	select {
	case n.slots <- struct{}{}:
	default:
		slog.Warn("ring: too many pushes in flight, skipped")
		return
	}
	go func() {
		defer func() { <-n.slots }()
		if err := n.send(message{org, person, call, from}); err != nil {
			slog.Warn("ring: push not sent", "err", err)
		}
	}()
}

func (n *Notifier) send(m message) error {
	ctx, cancel := context.WithTimeout(context.Background(), sendWithin)
	defer cancel()
	body, _ := json.Marshal(m)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, n.URL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Ring-Token", n.Token)
	res, err := n.Client.Do(req)
	if err != nil {
		return err
	}
	res.Body.Close()
	if res.StatusCode >= 300 {
		return &statusError{res.StatusCode}
	}
	return nil
}

type statusError struct{ code int }

func (e *statusError) Error() string { return "hub answered " + http.StatusText(e.code) }
