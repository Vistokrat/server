package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

// Resolving a table's complete preset now requires Rust before the first seat.
func TestStandaloneAdmissionRejectsMissingEngine(t *testing.T) {
	dir := t.TempDir()
	h := &hub{
		engine: filepath.Join(dir, "absent-room"), dir: dir, newRoomRules: defaultRules,
		rooms: make(map[string]*room), players: make(map[string]player), now: time.Now,
	}
	srv := httptest.NewUnstartedServer(h)
	h.authority = srv.Listener.Addr().String()
	srv.Start()
	t.Cleanup(srv.Close)

	host := testClient(t, srv.URL+apiPrefix)
	result := host.post("create", `{"seats":2,"target":5}`)
	if result.err != nil || result.status != http.StatusServiceUnavailable ||
		!reflect.DeepEqual(result.body, map[string]any{"error": "engine_unavailable"}) {
		t.Fatal("the first seat requires a pinned Rust preset")
	}
	h.Lock()
	defer h.Unlock()
	if len(h.players) != 0 || len(h.rooms) != 0 {
		t.Fatal("missing adapter left an occupied room")
	}
}

func TestMissingEngineBeforeLastSeat(t *testing.T) {
	url, h := testServerHub(t)
	host := testClient(t, url)
	guest := testClient(t, url)
	admission := host.post("create", `{"seats":2,"target":5}`).expect(t, true)
	h.Lock()
	h.engine = filepath.Join(h.dir, "absent-room")
	h.Unlock()
	host.token = admission["token"].(string)
	before := host.post("lobby", "{}").expect(t, true)
	if before["members"] != 1.0 || before["seats"] != 2.0 {
		t.Fatal("invalid initial lobby")
	}
	join := guest.post("join", fmt.Sprintf(`{"room":%q}`, admission["room"]))
	if join.err != nil || join.status != http.StatusServiceUnavailable ||
		!reflect.DeepEqual(join.body, map[string]any{"error": "engine_unavailable"}) {
		t.Fatal("the last seat requires the engine")
	}
	if after := host.post("lobby", "{}").expect(t, true); !reflect.DeepEqual(before, after) {
		t.Fatal("failed admission changed lobby")
	}
	if host.post("view", "{}").expect(t, false)["error"] != "waiting" {
		t.Fatal("invalid game after failed admission")
	}
	host.post("leave", "{}").expect(t, true)
	if host.post("lobby", "{}").expect(t, false)["error"] != "invalid_session" {
		t.Fatal("seat remained valid after cancellation")
	}
}
