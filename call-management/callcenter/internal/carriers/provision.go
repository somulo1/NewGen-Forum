package carriers

import (
	"context"
	"errors"
	"log/slog"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"

	"callcenter/internal/engine/ari"
)

const (
	class    = "res_pjsip"
	regClass = "res_pjsip_outbound_registration"
)

// object is one PJSIP object of a trunk as Asterisk keeps it in memory.
type object struct {
	class, typ, id string
	fields         []ari.Field
}

var transports = map[string]string{"tls": "transport-carrier-tls", "tcp": "transport-tcp", "udp": "transport-udp"}

// objects describes trunk t to Asterisk: an endpoint that can only be identified by the carrier's addresses or by the
// secret contact the trunk registers (never by the caller's own claims), its address, its sign-in and its registration.
func objects(t *Trunk, password string) []object {
	f := func(kv ...string) []ari.Field {
		out := make([]ari.Field, 0, len(kv)/2)
		for i := 0; i+1 < len(kv); i += 2 {
			if kv[i+1] != "" {
				out = append(out, ari.Field{Attribute: kv[i], Value: kv[i+1]})
			}
		}
		return out
	}
	tr := transports[t.Transport]
	server := "sip:" + t.Host + ":" + strconv.Itoa(t.Port) + ";transport=" + t.Transport
	auth := ""
	if t.Username != "" {
		auth = t.Endpoint + "-auth"
	}
	media := ""
	if t.Transport == "tls" {
		media = "sdes"
	}
	identifyBy := "ip"
	if t.Register {
		identifyBy = "ip,request_uri"
	}
	out := []object{}
	if auth != "" {
		out = append(out, object{class, "auth", auth, f("auth_type", "userpass", "username", t.Username, "password", password)})
	}
	out = append(out,
		object{class, "aor", t.Endpoint, f("contact", server, "qualify_frequency", "60")},
		object{class, "endpoint", t.Endpoint, f("transport", tr, "context", "from-org-trunk", "aors", t.Endpoint, "outbound_auth", auth,
			"disallow", "all", "allow", "alaw,ulaw,g722", "direct_media", "no", "rtp_symmetric", "yes", "force_rport", "yes",
			"rewrite_contact", "yes", "dtmf_mode", "rfc4733", "identify_by", identifyBy, "media_encryption", media,
			"trust_id_inbound", "no", "send_pai", "yes")})
	match := make([]string, len(t.InboundIPs))
	for i, p := range t.InboundIPs {
		match[i] = p.String()
	}
	contact := ""
	if t.Register {
		contact = t.Contact
	}
	if len(match) > 0 || contact != "" {
		out = append(out, object{class, "identify", t.Endpoint, f("endpoint", t.Endpoint, "match", strings.Join(match, ","), "match_request_uri", contact)})
	}
	if t.Register {
		out = append(out, object{regClass, "registration", t.Endpoint, f("transport", tr, "server_uri", server,
			"client_uri", "sip:"+t.Username+"@"+t.Host, "contact_user", t.Contact, "outbound_auth", auth, "retry_interval", "60",
			"forbidden_retry_interval", "600", "expiration", "300", "line", "yes", "endpoint", t.Endpoint)})
	}
	return out
}

// put pushes a trunk to one node; a trunk that is switched off is taken away instead.
func put(ctx context.Context, c ari.Configurer, t *Trunk, password string) error {
	if !t.Active {
		return drop(ctx, c, t.Endpoint)
	}
	var errs []error
	for _, o := range objects(t, password) {
		errs = append(errs, c.PutConfig(ctx, o.class, o.typ, o.id, o.fields))
	}
	return errors.Join(errs...)
}

func drop(ctx context.Context, c ari.Configurer, endpoint string) error {
	return errors.Join(
		c.DeleteConfig(ctx, regClass, "registration", endpoint),
		c.DeleteConfig(ctx, class, "identify", endpoint),
		c.DeleteConfig(ctx, class, "endpoint", endpoint),
		c.DeleteConfig(ctx, class, "aor", endpoint),
		c.DeleteConfig(ctx, class, "auth", endpoint+"-auth"))
}

// apply pushes a change to every node; a node that is down gets it at its next Sync.
func (s *Service) apply(ctx context.Context, t *Trunk, password string, remove bool) {
	for _, c := range s.Nodes() {
		var err error
		if remove {
			err = drop(ctx, c, t.Endpoint)
		} else {
			err = put(ctx, c, t, password)
		}
		if err != nil {
			slog.Warn("carriers: node not updated", "trunk", t.Endpoint, "err", err)
		}
	}
}

// Sync pushes every organisation's trunks to a node; the engine calls it each time it starts serving the node.
func (s *Service) Sync(ctx context.Context, c ari.Configurer) error {
	rows, err := s.St.Owner.Query(ctx, `select `+trunkCols+` from cc.trunks where org_id is not null`)
	if err != nil {
		return err
	}
	list, err := pgx.CollectRows(rows, scanTrunk)
	if err != nil {
		return err
	}
	var errs []error
	for i := range list {
		t := &list[i]
		pw, err := s.password(t)
		if err == nil {
			err = put(ctx, c, t, pw)
		}
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}
