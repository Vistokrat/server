package main

import (
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

func assertUpgrade(t *testing.T, reply testReply, reason string) {
	t.Helper()
	if reply.err != nil || reply.status != http.StatusUpgradeRequired ||
		reply.headers.Get("Upgrade") != "Vistokrat/2" ||
		!reflect.DeepEqual(reply.body, map[string]any{"error": reason}) {
		t.Fatalf("want 426 %s and no game or credential, got HTTP %d (%v)", reason, reply.status, reply.err)
	}
}

func assertVersions(t *testing.T, reply testReply, update string) map[string]any {
	t.Helper()
	data := reply.expect(t, true)
	for key, value := range map[string]string{
		"X-Vistokrat-Protocol": "2", "X-Vistokrat-Rules": "1",
		"X-Vistokrat-Engine": "0.1.1", "X-Vistokrat-Update": update,
		"X-Vistokrat-Server": "0.3.0", "X-Vistokrat-Engine-Build": "0.1.1+2",
		"X-Vistokrat-Friends": "1", "X-Vistokrat-Chat": "1", "X-Vistokrat-Fill": "1",
	} {
		if got := reply.headers.Values(key); len(got) != 1 || got[0] != value {
			t.Fatalf("unexpected %s response: %q", key, got)
		}
	}
	return data
}

func TestPreviousReleaseMayStillPlay(t *testing.T) {
	url := testServer(t)
	previous := testClient(t, url)
	// Reproduce a 0.1.15 client that knows only the four base headers.
	previous.versions = make(http.Header)
	previous.versions.Set("X-Vistokrat-App", "0.1.15")
	previous.versions.Set("X-Vistokrat-Engine", "0.1.1")
	previous.versions.Set("X-Vistokrat-Protocol", "2")
	previous.versions.Set("X-Vistokrat-Rules", "1")
	created := assertVersions(t, previous.post("create", `{"seats":2}`), "current")
	previous.token = created["token"].(string)
	current := testClient(t, url)
	current.versions.Set("X-Vistokrat-App", "0.1.16")
	joined := assertVersions(t, current.post("join", fmt.Sprintf(`{"room":%q}`, created["room"])), "current")
	current.token = joined["token"].(string)
	for _, seat := range []testSeat{previous, current} {
		assertVersions(t, seat.post("lobby", "{}"), "current")
		assertVersions(t, seat.post("view", "{}"), "current")
	}
}

func TestFeatureVersionsCheckedBeforeJSON(t *testing.T) {
	url, h := testServerHub(t)
	base := testClient(t, url)
	base.versions.Set("X-Vistokrat-App", "0.1.16")
	const friends = "X-Vistokrat-Friends"
	const chat = "X-Vistokrat-Chat"
	const fill = "X-Vistokrat-Fill"
	for _, key := range []string{friends, chat, fill} {
		base.versions.Del(key)
	}
	assertVersions(t, base.post("status", "{}"), "current")
	for _, tc := range []struct {
		route string
		keys  []string
	}{{"friends", []string{friends}}, {"pulse", []string{friends}},
		{"messages", []string{friends, chat}}, {"fill", []string{fill}}} {
		t.Run(tc.route, func(t *testing.T) {
			client := base
			client.versions = base.versions.Clone()
			for _, key := range tc.keys {
				client.versions.Set(key, "1")
			}
			// A compatible request must reach the JSON decoder.
			refusedVote(t, client.post(tc.route, "{"), "invalid_json")
			legacy := client
			legacy.versions = client.versions.Clone()
			legacy.versions.Set("X-Vistokrat-App", "0.1.15")
			assertUpgrade(t, legacy.post(tc.route, "{"), "feature_mismatch")
			for _, key := range tc.keys {
				bad := client
				bad.versions = client.versions.Clone()
				bad.versions.Del(key)
				assertUpgrade(t, bad.post(tc.route, "{"), "feature_mismatch")
				for _, wrong := range []string{"", "0", "2", "01", "1, 1"} {
					bad.versions.Set(key, wrong)
					assertUpgrade(t, bad.post(tc.route, "{"), "feature_mismatch")
					assertUpgrade(t, bad.post("status", "{}"), "feature_mismatch")
				}
				bad.versions.Set(key, "1")
				bad.versions.Add(key, "1")
				assertUpgrade(t, bad.post(tc.route, "{"), "feature_mismatch")
				assertUpgrade(t, bad.post("status", "{}"), "feature_mismatch")
			}
		})
	}
	h.Lock()
	defer h.Unlock()
	if len(h.rooms) != 0 || len(h.players) != 0 || len(h.book.entries) != 0 || len(h.social.book.Links) != 0 {
		t.Fatal("incompatible feature request changed server state")
	}
}

func TestVersionGateBeforeRoomCreation(t *testing.T) {
	url, h := testServerHub(t)
	client := testClient(t, url)
	if !strings.HasSuffix(url, "/v2/") {
		t.Fatal("expected protocol v2")
	}
	const input = `{"seats":3}`
	legacy := testClient(t, strings.TrimSuffix(url, "/v2/")+"/v1/")
	assertUpgrade(t, legacy.post("create", input), "update_required")
	clear(legacy.versions)
	assertUpgrade(t, legacy.post("create", input), "update_required")
	for _, tc := range []struct{ header, wrong, reason string }{
		{"X-Vistokrat-App", "0.1.13", "update_required"},
		{"X-Vistokrat-App", "0.1.14", "update_required"},
		{"X-Vistokrat-App", "0.1.17", "update_required"},
		{"X-Vistokrat-Engine", "0.1.10", "engine_incompatible"},
		{"X-Vistokrat-Engine", "0.1.1+2", "engine_incompatible"},
		{"X-Vistokrat-Engine", "0.1.1+3", "engine_incompatible"},
		{"X-Vistokrat-Protocol", "1", "protocol_mismatch"},
		{"X-Vistokrat-Rules", "01", "rules_mismatch"},
	} {
		t.Run(tc.header, func(t *testing.T) {
			bad := client
			bad.versions = client.versions.Clone()
			original := bad.versions.Get(tc.header)
			bad.versions.Del(tc.header)
			assertUpgrade(t, bad.post("create", input), tc.reason)
			bad.versions.Set(tc.header, tc.wrong)
			assertUpgrade(t, bad.post("create", input), tc.reason)
			bad.versions.Set(tc.header, original+","+original)
			assertUpgrade(t, bad.post("create", input), tc.reason)
			bad.versions.Set(tc.header, original)
			bad.versions.Add(tc.header, original)
			assertUpgrade(t, bad.post("create", input), tc.reason)
		})
	}
	h.Lock()
	defer h.Unlock()
	if len(h.rooms) != 0 || len(h.players) != 0 {
		t.Fatal("incompatible clients allocated a room or a seat")
	}
}

func TestMixedEnginesRetriesAndReconnect(t *testing.T) {
	if serverEngine != "0.1.1+2" {
		t.Fatal("review the client compatibility matrix before changing the private engine build")
	}
	url, h := testServerHub(t)
	host, guest := testClient(t, url), testClient(t, url)
	guest.versions.Set(engineHeader, "0.1.0")
	const create = `{"seats":2,"request":"11111111111111111111111111111111"}`
	owner := assertVersions(t, host.post("create", create), "current")
	host.token = owner["token"].(string)
	join := fmt.Sprintf(`{"room":%q,"request":"22222222222222222222222222222222"}`, owner["room"])
	old := testClient(t, url)
	old.versions.Set(rulesHeader, "2")
	assertUpgrade(t, old.post("create", create), "rules_mismatch")
	assertUpgrade(t, old.post("join", join), "rules_mismatch")
	before := assertVersions(t, host.post("lobby", "{}"), "current")
	if before["members"] != 1.0 {
		t.Fatal("failed admission consumed the last seat")
	}
	seat := assertVersions(t, guest.post("join", join), "recommended")
	assertUpgrade(t, old.post("join", join), "rules_mismatch")
	if retry := assertVersions(t, guest.post("join", join), "recommended"); !reflect.DeepEqual(seat, retry) {
		t.Fatal("valid retry lost the original seat")
	}
	guest.token = seat["token"].(string)
	initial := assertVersions(t, guest.post("view", "{}"), "recommended")
	current := assertVersions(t, host.post("view", "{}"), "current")
	state := current["state"].(map[string]any)
	actor := state["game"].(map[string]any)["actor"].(float64)
	acting := []testSeat{host, guest}[int(actor)]
	old.token = acting.token
	for _, route := range []string{"view", "lobby", "act", "propose", "vote", "next", "leave"} {
		assertUpgrade(t, old.post(route, `{"rev":1,"id":"pass"}`), "rules_mismatch")
	}
	// A new client process holding the valid saved seat must negotiate too.
	restored := testClient(t, url)
	restored.token = guest.token
	restored.versions.Del(protocolHeader)
	assertUpgrade(t, restored.post("lobby", "{}"), "protocol_mismatch")
	restored.versions.Set(protocolHeader, "2")
	assertVersions(t, restored.post("lobby", "{}"), "current")
	after := assertVersions(t, restored.post("view", "{}"), "current")
	if !reflect.DeepEqual(initial, after) ||
		!reflect.DeepEqual(current, assertVersions(t, host.post("view", "{}"), "current")) {
		t.Fatal("rejected action changed revision, cards, control or score")
	}
	checkMutation(t, acting.post("act", `{"rev":1,"generation":0,"id":"pass"}`), 2)
	h.Lock()
	defer h.Unlock()
	if len(h.players) != 2 || len(h.rooms) != 1 {
		t.Fatal("retry duplicated an admission")
	}
}

func TestPinnedPresetSurvivesChangeToNewRoomDefaults(t *testing.T) {
	url, h := testServerHub(t)
	host := testClient(t, url)
	const create = `{"seats":3,"target":15,"request":"1234567890abcdef1234567890abcdef"}`
	owner := assertVersions(t, host.post("create", create), "current")
	code := owner["room"].(string)
	host.token = owner["token"].(string)
	h.Lock()
	pin := h.rooms[code].rules
	// Simulate a future default that this client cannot use. A lobby which
	// has not yet dealt must still use its own edition after the change.
	h.newRoomRules = 2
	h.Unlock()
	if pin.edition != 1 || !strings.Contains(pin.preset, `"target":15`) ||
		!strings.Contains(pin.preset, `"whist_ten":true`) || !strings.Contains(pin.preset, `"progress":[1]`) {
		t.Fatal("the room never received its full preset")
	}
	assertUpgrade(t, host.post("create", `{"seats":3}`), "rules_mismatch")
	if retry := assertVersions(t, host.post("create", create), "current"); !reflect.DeepEqual(owner, retry) {
		t.Fatal("new defaults changed a previously accepted request")
	}
	players := []testSeat{host, testClient(t, url), testClient(t, url)}
	for i := 1; i < len(players); i++ {
		admission := assertVersions(t, players[i].post("join", fmt.Sprintf(`{"room":%q}`, code)), "current")
		players[i].token = admission["token"].(string)
	}
	rev := 1
	for _, id := range []string{"bid:0", "pass", "pass", "take", "discard", "order:0", "pass", "pass"} {
		view, _ := host.view(t, 0, rev)
		actor := view.Game.Actor
		if id == "discard" {
			own, _ := players[actor].view(t, actor, rev)
			id = fmt.Sprintf("discard:%d:%d", own.Game.Hand[0], own.Game.Hand[11])
		}
		checkMutation(t, players[actor].post("act", fmt.Sprintf(`{"rev":%d,"id":%q}`, rev, id)), rev+1)
		rev++
	}
	before := assertVersions(t, host.post("view", "{}"), "current")
	bad := host.post("next", fmt.Sprintf(`{"rev":%d,"rules":{"target":1}}`, rev))
	if bad.expect(t, false)["error"] != "invalid_json" ||
		!reflect.DeepEqual(before, assertVersions(t, host.post("view", "{}"), "current")) {
		t.Fatal("next accepted a different set of rules")
	}
	checkMutation(t, host.post("next", fmt.Sprintf(`{"rev":%d}`, rev)), rev+1)
	for seat, c := range players {
		v, _ := c.view(t, seat, rev+1)
		if v.Deal != 2 || v.Rules.Target != 15 {
			t.Fatal("next deal lost room conditions")
		}
	}
	h.Lock()
	defer h.Unlock()
	if h.rooms[code].rules != pin {
		t.Fatal("the room pin changed")
	}
}

func TestRuleDriftRefusesSeatProjection(t *testing.T) {
	url, h := testServerHub(t)
	seats, code := testTable(t, url, 2)
	host := seats[0]
	original := assertVersions(t, host.post("view", "{}"), "current")
	h.Lock()
	table := h.rooms[code]
	clear(table.cache)
	pin := table.rules
	// Simulate a damaged pin with the same edition, profile and target.
	table.rules.preset = strings.Replace(pin.preset, `"whist_ten":true`, `"whist_ten":false`, 1)
	h.Unlock()
	got := host.post("view", "{}")
	if got.err != nil || got.status != http.StatusServiceUnavailable ||
		!reflect.DeepEqual(got.body, map[string]any{"error": "view_unavailable"}) {
		t.Fatal("a mismatched projection released a hand")
	}
	h.Lock()
	table.rules = pin
	cached := len(table.cache)
	h.Unlock()
	if cached != 0 || !reflect.DeepEqual(original, assertVersions(t, host.post("view", "{}"), "current")) {
		t.Fatal("rejected projection left a cache entry or changed the game")
	}
}
