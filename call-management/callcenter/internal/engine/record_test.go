package engine_test

import (
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"callcenter/internal/auth"
	"callcenter/internal/engine/ari"
)

func TestAnsweredCallsAreRecordedEncryptedAndPlayedOnlyByThoseAllowed(t *testing.T) {
	r := newRig(t)
	o := r.e.NewOrg("1001")
	r.e.Must(400, "PUT", "/v1/admin/org", o.Admin, map[string]any{"slug": o.Slug, "country": "KE", "timezone": "Africa/Nairobi", "record_calls": true, "recording_days": 0})
	r.e.Must(200, "PUT", "/v1/admin/org", o.Admin, map[string]any{"slug": o.Slug, "country": "KE", "timezone": "Africa/Nairobi", "record_calls": true, "recording_days": 30})

	r.start("inbound", &ari.Channel{ID: "rec-1", Caller: ari.Party{Number: "+254712000333"}, Vars: map[string]string{"HUB_DID": o.DID}})
	leg := r.ari.legs[0]
	r.dial(leg, "ANSWER")
	call := r.lastCall(t, o.ID).ID.String()
	r.ari.has(t, "record "+call+"-1")
	r.ev("RecordingFinished", nil, func(e *ari.Event) { e.Recording = &ari.Recording{Name: call + "-1", Duration: 42} })
	r.ev("RecordingFinished", nil, func(e *ari.Event) { e.Recording = &ari.Recording{Name: "unknown-1"} }) // ignored

	var id, path string
	for i := 0; i < 100 && id == ""; i++ {
		time.Sleep(20 * time.Millisecond)
		_ = r.e.St.Owner.QueryRow(r.ctx, `select id, path from cc.recordings where call_id = $1`, call).Scan(&id, &path)
	}
	if id == "" {
		t.Fatal("the recording was not saved")
	}
	raw, err := os.ReadFile(filepath.Join(r.e.Cfg.RecordingsDir, path))
	if err != nil || strings.Contains(string(raw), "RIFF audio") {
		t.Fatalf("the stored file must be encrypted: %v", err)
	}
	for i := 0; i < 50; i++ {
		if r.ari.contains("delete stored " + call + "-1") {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	r.ari.has(t, "delete stored "+call+"-1")

	r.e.Must(403, "GET", "/v1/recordings", o.People["1001"].Token, nil)
	listener := r.e.Token(o.People["1001"].ID, o.ID, auth.Recordings)
	list := r.e.Must(200, "GET", "/v1/recordings?call="+call, listener, nil)["recordings"].([]any)
	if len(list) != 1 || list[0].(map[string]any)["duration_ms"].(float64) != 42000 {
		t.Fatalf("list: %v", list)
	}
	r.e.Must(400, "GET", "/v1/recordings?call=nope", listener, nil)
	r.e.Must(404, "GET", "/v1/recordings/"+id+"/audio", r.e.Token(o.People["1001"].ID, r.e.NewOrg().ID, auth.Recordings), nil)

	req := httptest.NewRequest("GET", "/v1/recordings/"+id+"/audio", nil)
	req.Header.Set("Authorization", "Bearer "+listener)
	rec := httptest.NewRecorder()
	r.e.Public.ServeHTTP(rec, req)
	body, _ := io.ReadAll(rec.Body)
	if rec.Code != 200 || string(body) != "RIFF audio of "+call+"-1" || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("play: %d %q", rec.Code, body)
	}
	var plays int
	_ = r.e.St.Owner.QueryRow(r.ctx, `select count(*) from cc.audit_events where org_id = $1 and action = 'recording.play'`, o.ID).Scan(&plays)
	if plays != 1 {
		t.Fatalf("plays audited: %d", plays)
	}

	r.e.Must(403, "DELETE", "/v1/recordings/"+id, listener, nil)
	if _, err := r.e.St.Owner.Exec(r.ctx, `update cc.recordings set expires_at = now() - interval '1 second' where id = $1`, id); err != nil {
		t.Fatal(err)
	}
	if n, err := r.e.Rec.Purge(r.ctx); err != nil || n < 1 {
		t.Fatalf("purge: %d %v", n, err)
	}
	if _, err := os.Stat(filepath.Join(r.e.Cfg.RecordingsDir, path)); !os.IsNotExist(err) {
		t.Fatal("the file outlived its retention")
	}
	r.e.Must(404, "GET", "/v1/recordings/"+id+"/audio", listener, nil)
}

func TestAdminDeletesARecording(t *testing.T) {
	r := newRig(t)
	o := r.e.NewOrg("1001")
	r.e.Must(200, "PUT", "/v1/admin/org", o.Admin, map[string]any{"slug": o.Slug, "country": "KE", "timezone": "Africa/Nairobi", "record_calls": true})
	r.start("inbound", &ari.Channel{ID: "rec-2", Caller: ari.Party{Number: "+254712000444"}, Vars: map[string]string{"HUB_DID": o.DID}})
	r.dial(r.ari.legs[0], "ANSWER")
	call := r.lastCall(t, o.ID).ID.String()
	r.ev("RecordingFinished", nil, func(e *ari.Event) { e.Recording = &ari.Recording{Name: call + "-1", Duration: 3} })
	var id string
	for i := 0; i < 100 && id == ""; i++ {
		time.Sleep(20 * time.Millisecond)
		_ = r.e.St.Owner.QueryRow(r.ctx, `select id from cc.recordings where call_id = $1`, call).Scan(&id)
	}
	admin := r.e.Token(o.People["1001"].ID, o.ID, auth.Recordings, auth.Admin)
	r.e.Must(404, "DELETE", "/v1/recordings/not-an-id", admin, nil)
	r.e.Must(204, "DELETE", "/v1/recordings/"+id, admin, nil)
	r.e.Must(404, "DELETE", "/v1/recordings/"+id, admin, nil)
}
