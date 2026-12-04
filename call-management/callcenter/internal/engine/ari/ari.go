// Package ari speaks Asterisk's REST Interface: plain HTTPS requests for commands and one WebSocket for events. Only the
// standard library and a WebSocket client are used, so there is no third-party ARI library to fall out of maintenance.
package ari

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/coder/websocket"
)

type Client struct {
	Base, User, Pass, App string
	HTTP                  *http.Client
}

func New(base, user, pass, app string, h *http.Client) *Client {
	if h == nil {
		h = &http.Client{Timeout: 5 * time.Second}
	}
	return &Client{Base: strings.TrimRight(base, "/"), User: user, Pass: pass, App: app, HTTP: h}
}

type Party struct {
	Name   string `json:"name"`
	Number string `json:"number"`
}

type Channel struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	State    string `json:"state"`
	Caller   Party  `json:"caller"`
	Dialplan struct {
		Exten string `json:"exten"`
	} `json:"dialplan"`
	Vars map[string]string `json:"channelvars"`
}

// Error is a non-2xx answer from Asterisk.
type Error struct {
	Status int
	Body   string
}

func (e *Error) Error() string { return fmt.Sprintf("ari: %d %s", e.Status, e.Body) }

// NotFound says the channel or bridge is already gone, which is normal when the other side hung up first.
func NotFound(err error) bool { e, ok := err.(*Error); return ok && e.Status == 404 }

func (c *Client) do(ctx context.Context, method, path string, q url.Values, body, out any) error {
	u := c.Base + "/ari" + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, rd)
	if err != nil {
		return err
	}
	req.SetBasicAuth(c.User, c.Pass)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode/100 != 2 {
		return &Error{Status: resp.StatusCode, Body: strings.TrimSpace(string(data))}
	}
	if out != nil && len(data) > 0 {
		return json.Unmarshal(data, out)
	}
	return nil
}

// Create makes a channel to endpoint that sits in our application without dialling yet (set variables, then Dial).
func (c *Client) Create(ctx context.Context, id, endpoint string, args ...string) error {
	q := url.Values{"endpoint": {endpoint}, "app": {c.App}, "channelId": {id}, "appArgs": {strings.Join(args, ",")}}
	return c.do(ctx, http.MethodPost, "/channels/create", q, nil, nil)
}

func (c *Client) SetVar(ctx context.Context, ch, name, value string) error {
	return c.do(ctx, http.MethodPost, "/channels/"+url.PathEscape(ch)+"/variable", url.Values{"variable": {name}, "value": {value}}, nil, nil)
}

func (c *Client) Dial(ctx context.Context, ch, caller string, timeout int) error {
	q := url.Values{"timeout": {strconv.Itoa(timeout)}}
	if caller != "" {
		q.Set("caller", caller)
	}
	return c.do(ctx, http.MethodPost, "/channels/"+url.PathEscape(ch)+"/dial", q, nil, nil)
}

func (c *Client) Answer(ctx context.Context, ch string) error {
	return c.do(ctx, http.MethodPost, "/channels/"+url.PathEscape(ch)+"/answer", nil, nil, nil)
}

func (c *Client) Ring(ctx context.Context, ch string) error {
	return c.do(ctx, http.MethodPost, "/channels/"+url.PathEscape(ch)+"/ring", nil, nil, nil)
}

// Hangup ends a channel; reason is an ARI reason (normal, busy, congestion, no_answer, rejected, unallocated, answered_elsewhere).
func (c *Client) Hangup(ctx context.Context, ch, reason string) error {
	err := c.do(ctx, http.MethodDelete, "/channels/"+url.PathEscape(ch), url.Values{"reason": {reason}}, nil, nil)
	if NotFound(err) {
		return nil
	}
	return err
}

func (c *Client) Bridge(ctx context.Context, id string, channels ...string) error {
	if err := c.do(ctx, http.MethodPost, "/bridges/"+url.PathEscape(id), url.Values{"type": {"mixing"}}, nil, nil); err != nil {
		return err
	}
	return c.do(ctx, http.MethodPost, "/bridges/"+url.PathEscape(id)+"/addChannel", url.Values{"channel": {strings.Join(channels, ",")}}, nil, nil)
}

func (c *Client) DestroyBridge(ctx context.Context, id string) error {
	err := c.do(ctx, http.MethodDelete, "/bridges/"+url.PathEscape(id), nil, nil, nil)
	if NotFound(err) {
		return nil
	}
	return err
}

// MOH starts or stops music on hold for a channel that is not in a bridge.
func (c *Client) MOH(ctx context.Context, ch string, on bool) error {
	m := http.MethodPost
	if !on {
		m = http.MethodDelete
	}
	err := c.do(ctx, m, "/channels/"+url.PathEscape(ch)+"/moh", nil, nil, nil)
	if NotFound(err) {
		return nil
	}
	return err
}

// Join adds a channel to an existing bridge; Leave takes it out.
func (c *Client) Join(ctx context.Context, bridge, ch string) error {
	return c.do(ctx, http.MethodPost, "/bridges/"+url.PathEscape(bridge)+"/addChannel", url.Values{"channel": {ch}}, nil, nil)
}

func (c *Client) Leave(ctx context.Context, bridge, ch string) error {
	err := c.do(ctx, http.MethodPost, "/bridges/"+url.PathEscape(bridge)+"/removeChannel", url.Values{"channel": {ch}}, nil, nil)
	if NotFound(err) {
		return nil
	}
	return err
}

func (c *Client) Play(ctx context.Context, ch, playbackID, media string) error {
	return c.do(ctx, http.MethodPost, "/channels/"+url.PathEscape(ch)+"/play/"+url.PathEscape(playbackID), url.Values{"media": {media}}, nil, nil)
}

// StopPlay stops a playback early (the caller pressed a key); one already finished is not an error.
func (c *Client) StopPlay(ctx context.Context, playbackID string) error {
	err := c.do(ctx, http.MethodDelete, "/playbacks/"+url.PathEscape(playbackID), nil, nil, nil)
	if NotFound(err) {
		return nil
	}
	return err
}

// RecordChannel records what the caller says after a beep, until they press # or maxSec passes (wav, kept on the node).
func (c *Client) RecordChannel(ctx context.Context, ch, name string, maxSec int) error {
	q := url.Values{"name": {name}, "format": {"wav"}, "ifExists": {"overwrite"}, "beep": {"true"}, "terminateOn": {"#"},
		"maxDurationSeconds": {strconv.Itoa(maxSec)}, "maxSilenceSeconds": {"15"}}
	return c.do(ctx, http.MethodPost, "/channels/"+url.PathEscape(ch)+"/record", q, nil, nil)
}

func (c *Client) Channels(ctx context.Context) ([]Channel, error) {
	var out []Channel
	return out, c.do(ctx, http.MethodGet, "/channels", nil, nil, &out)
}

// Event is one ARI event; only the fields the engine uses are decoded.
type Event struct {
	Type       string   `json:"type"`
	Args       []string `json:"args"`
	Channel    *Channel `json:"channel"`
	Peer       *Channel `json:"peer"`
	DialStatus string   `json:"dialstatus"`
	Cause      int      `json:"cause"`
	Playback   *struct {
		ID string `json:"id"`
	} `json:"playback"`
	Recording *Recording `json:"recording"`
	Digit     string     `json:"digit"`
}

// Recording is a node's recording as RecordingFinished reports it.
type Recording struct {
	Name     string `json:"name"`
	Duration int    `json:"duration"`
}

// Events connects the event WebSocket and delivers events until ctx ends or the connection drops (it returns the error;
// the caller reconnects).
func (c *Client) Events(ctx context.Context, out chan<- Event) error {
	u, err := url.Parse(c.Base + "/ari/events")
	if err != nil {
		return err
	}
	u.Scheme = map[string]string{"https": "wss", "http": "ws"}[u.Scheme]
	u.RawQuery = url.Values{"app": {c.App}, "subscribeAll": {"false"}}.Encode()
	h := http.Header{}
	req, _ := http.NewRequest(http.MethodGet, "/", nil)
	req.SetBasicAuth(c.User, c.Pass)
	h.Set("Authorization", req.Header.Get("Authorization"))
	hc := *c.HTTP
	hc.Timeout = 0 // the WebSocket client times out through the context instead
	dctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	ws, _, err := websocket.Dial(dctx, u.String(), &websocket.DialOptions{HTTPHeader: h, HTTPClient: &hc})
	cancel()
	if err != nil {
		return err
	}
	defer ws.CloseNow()
	ws.SetReadLimit(1 << 20)
	for {
		_, b, err := ws.Read(ctx)
		if err != nil {
			return err
		}
		var ev Event
		if json.Unmarshal(b, &ev) != nil {
			continue
		}
		select {
		case out <- ev:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}
