package ivr_test

import (
	"context"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"callcenter/internal/ivr"
	"callcenter/internal/testenv"
)

func voiced(t *testing.T, e *testenv.Env, org uuid.UUID) {
	t.Helper()
	for i := 0; i < 150; i++ {
		var left int
		_ = e.St.Owner.QueryRow(context.Background(), `select count(*) from cc.prompts where org_id = $1 and wav is null`, org).Scan(&left)
		if left == 0 {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("the voice did not read the prompts")
}

func TestStandardScriptIsSeededVoicedAndServedToTheNodesOnly(t *testing.T) {
	e := testenv.New(t)
	o := e.NewOrg("1001", "1002")
	e.Must(403, "GET", "/v1/routing/menus", o.People["1001"].Token, nil)
	out := e.Must(200, "GET", "/v1/routing/menus", o.Admin, nil)
	menus, prompts := out["menus"].([]any), out["prompts"].([]any)
	if len(menus) != 2 || len(prompts) != len(ivr.Standard) {
		t.Fatalf("seeded %d menus, %d prompts", len(menus), len(prompts))
	}
	e.Must(200, "GET", "/v1/routing/menus", o.Admin, nil)
	var queues, members int
	_ = e.St.Owner.QueryRow(context.Background(), `select count(*), (select count(*) from cc.queue_members where org_id = $1) from cc.queues where org_id = $1`, o.ID).Scan(&queues, &members)
	if queues != 3 || members != 6 {
		t.Fatalf("seeded %d queues with %d members", queues, members)
	}
	voiced(t, e, o.ID)

	req := httptest.NewRequest("GET", "/v1/routing/prompts/greeting/audio", nil)
	req.Header.Set("Authorization", "Bearer "+o.Admin)
	rec := httptest.NewRecorder()
	e.Public.ServeHTTP(rec, req)
	if rec.Code != 200 || !strings.HasPrefix(rec.Body.String(), "RIFF voice: Hello") {
		t.Fatalf("preview: %d %q", rec.Code, rec.Body.String())
	}

	media := e.IVR.Sounds(context.Background(), o.ID, ivr.PositionBefore, "number:3", ivr.PositionAfter, "missing")
	parts := strings.Split(media, ",")
	if len(parts) != 3 || parts[1] != "number:3" || !strings.HasPrefix(parts[0], "sound:http://media.test/media/") {
		t.Fatalf("media %q", media)
	}
	h := e.IVR.Media.Routes(e.IVR)
	get := func(path string) (int, string) {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
		b, _ := io.ReadAll(rec.Body)
		return rec.Code, string(b)
	}
	link := strings.TrimPrefix(parts[0], "sound:http://media.test")
	if code, body := get(link); code != 200 || body != "RIFF voice: "+ivr.Standard[ivr.PositionBefore] {
		t.Fatalf("node fetch: %d %q", code, body)
	}
	if code, _ := get(strings.Replace(link, "s=", "s=0", 1)); code != 404 {
		t.Fatal("a forged signature must not play")
	}

	e.Must(404, "PUT", "/v1/routing/prompts/nope", o.Admin, map[string]any{"text": "x"})
	e.Must(400, "PUT", "/v1/routing/prompts/greeting", o.Admin, map[string]any{"text": " "})
	e.Must(204, "PUT", "/v1/routing/prompts/greeting", o.Admin, map[string]any{"text": "Karibu."})
	if code, _ := get(link); code != 200 {
		t.Fatal("other prompts keep playing while one is reworded")
	}
	voiced(t, e, o.ID)
	if got := e.IVR.Sounds(context.Background(), o.ID, ivr.Greeting); got == "" {
		t.Fatal("the reworded greeting was not read again")
	}
	if err := e.IVR.SeedAll(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestMenusAreEditedWithinTheOrganisation(t *testing.T) {
	e := testenv.New(t)
	o, other := e.NewOrg("1001"), e.NewOrg("2001")
	out := e.Must(200, "GET", "/v1/routing/menus", o.Admin, nil)
	var main map[string]any
	for _, m := range out["menus"].([]any) {
		if m.(map[string]any)["main"] == true {
			main = m.(map[string]any)
		}
	}
	theirs := e.Must(200, "GET", "/v1/routing/menus", other.Admin, nil)["menus"].([]any)[0].(map[string]any)

	sub := map[string]any{"name": "Loans", "text": "For a new loan press 1.", "timeout_sec": 5, "retries": 1, "options": []any{
		map[string]any{"key": "1", "label": "New loan", "type": "extensions", "targets": []string{o.People["1001"].ExtID}},
		map[string]any{"key": "9", "type": "main"},
	}}
	e.Must(400, "POST", "/v1/routing/menus", o.Admin, map[string]any{"name": "", "text": "x", "timeout_sec": 5})
	e.Must(400, "POST", "/v1/routing/menus", o.Admin, map[string]any{"name": "X", "text": "x", "timeout_sec": 5, "options": []any{
		map[string]any{"key": "1", "type": "menu", "menu_id": theirs["id"]}}})
	e.Must(400, "POST", "/v1/routing/menus", o.Admin, map[string]any{"name": "X", "text": "x", "timeout_sec": 5, "options": []any{
		map[string]any{"key": "1", "type": "teleport"}}})
	created := e.Must(200, "POST", "/v1/routing/menus", o.Admin, sub)
	e.Must(409, "POST", "/v1/routing/menus", o.Admin, sub)

	main["options"] = append(main["options"].([]any), map[string]any{"key": "4", "label": "Loans", "type": "menu", "menu_id": created["id"]})
	e.Must(200, "PUT", "/v1/routing/menus/"+main["id"].(string), o.Admin, main)
	e.Must(400, "PUT", "/v1/routing/menus/"+main["id"].(string), other.Admin, main)
	e.Must(404, "PUT", "/v1/routing/menus/nope", o.Admin, main)

	e.Must(400, "DELETE", "/v1/routing/menus/"+main["id"].(string), o.Admin, nil)
	e.Must(400, "DELETE", "/v1/routing/menus/"+created["id"].(string), other.Admin, nil)
	e.Must(404, "DELETE", "/v1/routing/menus/nope", o.Admin, nil)
	e.Must(204, "DELETE", "/v1/routing/menus/"+created["id"].(string), o.Admin, nil)
	m, err := e.IVR.Menu(context.Background(), o.ID, nil)
	if err != nil || m.Option("4") == nil || m.Option("4").Type != ivr.ToRepeat {
		t.Fatalf("the key that led to the deleted menu should repeat: %+v %v", m, err)
	}
	e.Must(409, "GET", "/v1/routing/prompts/menu:"+created["id"].(string)+"/audio", o.Admin, nil)
}

func TestCallbacksAreKeptAndWorked(t *testing.T) {
	e := testenv.New(t)
	o := e.NewOrg("1001")
	e.Must(200, "GET", "/v1/routing/menus", o.Admin, nil)
	call := uuid.Must(uuid.NewV7())
	if _, err := e.St.Owner.Exec(context.Background(), `insert into cc.calls (id, org_id, direction, from_e164, to_e164, status, started_at)
		values ($1, $2, 'in', '+254712000444', $3, 'ended', now())`, call, o.ID, o.DID); err != nil {
		t.Fatal(err)
	}
	if err := e.IVR.AddCallback(context.Background(), o.ID, call, "+254712000444", nil); err != nil {
		t.Fatal(err)
	}
	agent := o.People["1001"].Token
	list := e.Must(200, "GET", "/v1/callbacks", agent, nil)["callbacks"].([]any)
	if len(list) != 1 || list[0].(map[string]any)["number"] != "+254712000444" {
		t.Fatalf("callbacks: %v", list)
	}
	id := list[0].(map[string]any)["id"].(string)
	e.Must(400, "PATCH", "/v1/callbacks/"+id, agent, map[string]any{"status": "lost"})
	e.Must(404, "PATCH", "/v1/callbacks/"+uuid.NewString(), agent, map[string]any{"status": "called"})
	e.Must(404, "PATCH", "/v1/callbacks/nope", agent, map[string]any{"status": "called"})
	e.Must(204, "PATCH", "/v1/callbacks/"+id, agent, map[string]any{"status": "called"})
}
