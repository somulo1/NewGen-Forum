package testenv

import (
	"fmt"
	"math/rand/v2"

	"github.com/google/uuid"

	"callcenter/internal/auth"
)

// Org is a set-up organisation: an admin, a trunk, one public number, and the people given extensions.
type Org struct {
	ID     uuid.UUID
	Slug   string
	Admin  string // admin token
	DID    string
	DIDID  string
	Trunk  string // Asterisk endpoint of its trunk
	People map[string]Person
}

type Person struct {
	ID       uuid.UUID
	Ext      string
	ExtID    string
	Token    string
	DeviceID string
	SIPUser  string
	Domain   string
}

// NewOrg sets up an organisation with extensions for the given numbers (each for a new person) and a number ringing them.
func (e *Env) NewOrg(exts ...string) *Org {
	o := &Org{ID: uuid.New(), Slug: fmt.Sprintf("t%x", rand.Uint64()), People: map[string]Person{}}
	adminPerson := uuid.New()
	o.Admin = e.Token(adminPerson, o.ID, auth.Admin, auth.Routing, auth.Use, auth.Supervise)
	e.Must(200, "PUT", "/v1/admin/org", o.Admin, map[string]any{"slug": o.Slug, "country": "KE", "timezone": "Africa/Nairobi"})
	o.Trunk = "trk-" + o.Slug
	e.Must(200, "PUT", "/internal/ops/trunks/"+o.Trunk, "internal", map[string]any{"endpoint": o.Trunk, "priority": 10, "active": true})
	o.DID = fmt.Sprintf("+2547%08d", rand.IntN(1e8))
	o.DIDID = e.Must(200, "PUT", "/internal/ops/numbers/"+o.DID, "internal", map[string]any{"org_id": o.ID, "trunk": o.Trunk})["id"].(string)
	var ids []string
	for _, x := range exts {
		pid := uuid.New()
		ext := e.Must(201, "POST", "/v1/admin/extensions", o.Admin, map[string]any{"number": x, "person_id": pid, "display_name": "Agent " + x})
		p := Person{ID: pid, Ext: x, ExtID: ext["id"].(string), Token: e.Token(pid, o.ID, auth.Use), Domain: o.Slug + ".sip.test"}
		dev := e.Must(201, "POST", "/v1/me/devices", p.Token, map[string]any{"kind": "web", "label": "laptop"})
		p.DeviceID = dev["device_id"].(string)
		p.SIPUser = dev["sip"].(map[string]any)["username"].(string)
		o.People[x] = p
		ids = append(ids, p.ExtID)
	}
	if len(ids) > 0 {
		e.Must(204, "PUT", "/v1/routing/numbers/"+o.DIDID, o.Admin, map[string]any{"label": "Main", "route": map[string]any{"type": "extensions", "targets": ids}})
	}
	return o
}
