package ari

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
)

// Field is one setting of a PJSIP object pushed to Asterisk's memory (sorcery "memory" wizard): organisations' own
// trunks live there, and the engine pushes them again whenever it (re)connects to a node.
type Field struct {
	Attribute string `json:"attribute"`
	Value     string `json:"value"`
}

// Configurer changes a node's in-memory PJSIP objects.
type Configurer interface {
	PutConfig(ctx context.Context, class, typ, id string, fields []Field) error
	DeleteConfig(ctx context.Context, class, typ, id string) error
}

// Storage reads and removes the recordings a node finished.
type Storage interface {
	Stored(ctx context.Context, name string, w io.Writer) error
	DeleteStored(ctx context.Context, name string) error
}

func configPath(class, typ, id string) string {
	return "/asterisk/config/dynamic/" + url.PathEscape(class) + "/" + url.PathEscape(typ) + "/" + url.PathEscape(id)
}

func (c *Client) PutConfig(ctx context.Context, class, typ, id string, fields []Field) error {
	return c.do(ctx, http.MethodPut, configPath(class, typ, id), nil, map[string]any{"fields": fields}, nil)
}

func (c *Client) DeleteConfig(ctx context.Context, class, typ, id string) error {
	err := c.do(ctx, http.MethodDelete, configPath(class, typ, id), nil, nil, nil)
	if NotFound(err) {
		return nil
	}
	return err
}

// Record records everything said on a bridge to a stored recording called name (wav, kept on the node until fetched).
func (c *Client) Record(ctx context.Context, bridge, name string) error {
	q := url.Values{"name": {name}, "format": {"wav"}, "ifExists": {"overwrite"}, "maxDurationSeconds": {"14400"}}
	return c.do(ctx, http.MethodPost, "/bridges/"+url.PathEscape(bridge)+"/record", q, nil, nil)
}

// StopRecording finishes a live recording (the node then sends RecordingFinished).
func (c *Client) StopRecording(ctx context.Context, name string) error {
	err := c.do(ctx, http.MethodPost, "/recordings/live/"+url.PathEscape(name)+"/stop", nil, nil, nil)
	if NotFound(err) {
		return nil
	}
	return err
}

// Stored streams a finished recording's audio to w.
func (c *Client) Stored(ctx context.Context, name string, w io.Writer) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.Base+"/ari/recordings/stored/"+url.PathEscape(name)+"/file", nil)
	if err != nil {
		return err
	}
	req.SetBasicAuth(c.User, c.Pass)
	resp, err := (&http.Client{Transport: c.HTTP.Transport}).Do(req) // long files: the caller's context bounds it
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return &Error{Status: resp.StatusCode, Body: fmt.Sprint("stored recording ", name)}
	}
	_, err = io.Copy(w, resp.Body)
	return err
}

func (c *Client) DeleteStored(ctx context.Context, name string) error {
	err := c.do(ctx, http.MethodDelete, "/recordings/stored/"+url.PathEscape(name), nil, nil, nil)
	if NotFound(err) {
		return nil
	}
	return err
}
