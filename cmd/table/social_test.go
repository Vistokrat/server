package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

type socialTestPlayer struct {
	testSeat
	key, id string
}

func makeSocialPlayer(t *testing.T, u, name string) socialTestPlayer {
	t.Helper()
	c := testClient(t, u)
	k := deviceKey()
	return socialTestPlayer{c, k, registerAt(t, c, k, name)["id"].(string)}
}

func (p socialTestPlayer) social(route string, params map[string]any) testReply {
	params["profileKey"] = p.key
	raw, err := json.Marshal(params)
	if err != nil {
		return testReply{err: err}
	}
	return p.post(route, string(raw))
}

func (p socialTestPlayer) contacts(action, peer string) testReply {
	form := map[string]any{"action": action}
	if peer != "" {
		form["peer"] = peer
	}
	return p.social("friends", form)
}

func (p socialTestPlayer) lookup(t *testing.T, peer string) map[string]any {
	t.Helper()
	data := p.contacts("list", "").expect(t, true)
	for _, item := range data["contacts"].([]any) {
		row := item.(map[string]any)
		if row["id"] == peer {
			return row
		}
	}
	return nil
}

func (p socialTestPlayer) read(peer, channel string) testReply {
	return p.social("messages", map[string]any{"peer": peer, "channel": channel})
}

func (p socialTestPlayer) say(peer, channel, request, text string) testReply {
	return p.social("messages", map[string]any{"peer": peer, "channel": channel, "request": request, "text": text})
}

func makeFriends(t *testing.T, a, b socialTestPlayer) string {
	t.Helper()
	a.contacts("request", b.id).expect(t, true)
	b.contacts("accept", a.id).expect(t, true)
	row := a.lookup(t, b.id)
	ch, ok := row["channel"].(string)
	if !ok || row["relation"] != "friend" || ch == "" || ch != b.lookup(t, a.id)["channel"] {
		t.Fatal("missing mutual channel")
	}
	return ch
}

func TestStatusNeverReservesAnIdentityOrSeat(t *testing.T) {
	u, h := testServerHub(t)
	client := testClient(t, u)
	for range 2 {
		reply := client.post("status", "{}")
		if !reflect.DeepEqual(reply.expect(t, true), map[string]any{"ok": true}) || reply.headers.Get("Cache-Control") != "no-store" {
			t.Fatal("probe must be anonymous and not cacheable")
		}
	}
	for _, bad := range []string{"[]", "null", `{"profileKey":"unused"}`} {
		refusedVote(t, client.post("status", bad), "invalid_json")
	}
	client.token = "unexpected"
	refusedVote(t, client.post("status", "{}"), "invalid_profile")
	h.Lock()
	defer h.Unlock()
	if len(h.book.entries) != 0 || len(h.rooms) != 0 || len(h.players) != 0 || len(h.search) != 0 || len(h.social.book.Links) != 0 || len(h.social.pulses) != 0 {
		t.Fatal("a presence probe allocated persistent or game state")
	}
}

func TestSocialTableSpectatorsNeverReceiveChatFields(t *testing.T) {
	u, _ := testServerHub(t)
	a, b, c := makeSocialPlayer(t, u, "Amber"), makeSocialPlayer(t, u, "Boris"), makeSocialPlayer(t, u, "Cora")
	channel := makeFriends(t, a, b)
	a.contacts("show", "").expect(t, true)
	req := deviceKey()[:32]
	const text = "only-in-the-private-conversation"
	id := a.say(b.id, channel, req, text).expect(t, true)["accepted"].(string)
	room := a.social("create", map[string]any{"seats": 3}).expect(t, true)["room"]
	c.token = c.social("join", map[string]any{"room": room}).expect(t, true)["token"].(string)
	check := func(reply testReply) {
		t.Helper()
		body, err := json.Marshal(reply.expect(t, true))
		if err != nil {
			t.Fatal(err)
		}
		for _, forbidden := range []string{text, channel, id, req, a.key, b.key, c.key, `"status":`, `"channel":`, `"visible":`, `"unread":`, `"messages":`, `"contacts":`} {
			if bytes.Contains(body, []byte(forbidden)) {
				t.Fatal("social data leaked into table view")
			}
		}
	}
	check(c.post("lobby", "{}"))
	b.social("join", map[string]any{"room": room}).expect(t, true)
	check(c.post("lobby", "{}"))
	check(c.post("view", "{}"))
	refusedVote(t, c.contacts("list", ""), "invalid_profile")
	if b.lookup(t, a.id)["unread"] != 1.0 {
		t.Fatal("room changed read receipts")
	}
}

func TestSocialHistoryProtectsUnreadAndReceipts(t *testing.T) {
	u, h := testServerHub(t)
	advanceClock(h, 0)
	a, b := makeSocialPlayer(t, u, "Alex"), makeSocialPlayer(t, u, "Bob")
	ch := makeFriends(t, a, b)
	first := ""
	long := strings.Repeat("🃏", 240)
	for i := 1; i <= 50; i++ {
		if i == 9 {
			refusedVote(t, a.say(b.id, ch, deviceKey()[:32], long), "social_limit")
		}
		if i%8 == 1 {
			advanceClock(h, 11*time.Second)
		}
		reply := a.say(b.id, ch, fmt.Sprintf("%032x", i), long).expect(t, true)
		if i == 1 {
			first = reply["accepted"].(string)
		}
	}
	next := deviceKey()[:32]
	refusedVote(t, a.say(b.id, ch, next, "next"), "chat_inbox_full")
	if data := b.read(a.id, ch).expect(t, true); data["unread"] != 50.0 || data["messages"].([]any)[0].(map[string]any)["id"] != first {
		t.Fatal("lost unread message")
	}
	ack := func(id string) testReply {
		return b.social("messages", map[string]any{"peer": a.id, "channel": ch, "seen": id})
	}
	if data := ack(first).expect(t, true); data["unread"] != 49.0 {
		t.Fatal("read beyond displayed messages")
	}
	a.say(b.id, ch, next, "next").expect(t, true)
	refusedVote(t, ack(first), "message_expired")
	refusedVote(t, a.say(b.id, ch, fmt.Sprintf("%032x", 1), long), "message_conflict")
	if data := b.read(a.id, ch).expect(t, true); data["unread"] != 50.0 || len(data["messages"].([]any)) != 50 {
		t.Fatal("bad retained history")
	}
}

func TestSocialPersistenceFailureLeavesBookUntouched(t *testing.T) {
	u, h := testServerHub(t)
	a, b := makeSocialPlayer(t, u, "Ken"), makeSocialPlayer(t, u, "Roy")
	ch := makeFriends(t, a, b)
	a.say(b.id, ch, deviceKey()[:32], "sample").expect(t, true)
	h.Lock()
	h.social.path = filepath.Join(t.TempDir(), "absent", "contacts.json")
	h.Unlock()
	for _, r := range []testReply{a.contacts("show", ""), b.contacts("block", a.id)} {
		if r.status != 503 || r.body["error"] != "unavailable" {
			t.Fatal("server should report storage failure")
		}
	}
	if b.lookup(t, a.id)["status"] != "hidden" || b.read(a.id, ch).expect(t, true)["unread"] != 1.0 {
		t.Fatal("failed commit changed chat or visible presence")
	}
}

func TestSocialRequiresConsentAndProtectsPresence(t *testing.T) {
	u, h := testServerHub(t)
	advanceClock(h, 0)
	a, b, c := makeSocialPlayer(t, u, "Alice"), makeSocialPlayer(t, u, "Bob"), makeSocialPlayer(t, u, "Carol")
	if data := a.contacts("list", "").expect(t, true); data["visible"] != false || len(data["contacts"].([]any)) != 0 {
		t.Fatal("identity not private by default")
	}
	for _, tag := range []string{"status", "friends", "messages", "pulse"} {
		a.post(tag, `{"profileKey":"not-a-key","id":"public"}`).expect(t, false)
	}
	a.contacts("request", a.id).expect(t, false)
	a.contacts("accept", b.id).expect(t, false)
	a.contacts("request", b.id).expect(t, true)
	a.contacts("request", b.id).expect(t, false)
	a.contacts("accept", b.id).expect(t, false)
	b.contacts("request", a.id).expect(t, false)
	c.contacts("accept", a.id).expect(t, false)
	waiting := b.lookup(t, a.id)
	if waiting["relation"] != "incoming" || len(waiting) != 3 || a.lookup(t, b.id)["relation"] != "outgoing" {
		t.Fatal("invalid pending view")
	}
	b.contacts("decline", a.id).expect(t, true)
	if a.lookup(t, b.id) != nil || b.lookup(t, a.id) != nil {
		t.Fatal("decline did not clear both sides")
	}
	b.contacts("request", a.id).expect(t, true)
	b.contacts("cancel", a.id).expect(t, true)
	ch := makeFriends(t, a, b)
	a.social("pulse", map[string]any{"active": true}).expect(t, true)
	if b.lookup(t, a.id)["status"] != "hidden" {
		t.Fatal("presence exposed before opt-in")
	}
	a.contacts("show", "").expect(t, true)
	if b.lookup(t, a.id)["status"] != "offline" {
		t.Fatal("a settings change marked an inactive device online")
	}
	a.social("pulse", map[string]any{"active": true}).expect(t, true)
	if row := b.lookup(t, a.id); row["status"] != "online" || row["lastSeen"] != nil {
		t.Fatal("missing opt-in or precise timestamp")
	}
	if c.lookup(t, a.id) != nil {
		t.Fatal("stranger saw a profile")
	}
	c.read(a.id, ch).expect(t, false)
	advanceClock(h, 61*time.Second)
	if b.lookup(t, a.id)["status"] != "recent" {
		t.Fatal("lost phone stayed online")
	}
	a.social("pulse", map[string]any{"active": true}).expect(t, true)
	a.social("pulse", map[string]any{"active": false}).expect(t, true)
	if b.lookup(t, a.id)["status"] != "recent" {
		t.Fatal("background phone stayed online")
	}
	a.contacts("hide", "").expect(t, true)
	if b.lookup(t, a.id)["status"] != "hidden" {
		t.Fatal("visibility change not applied")
	}
	before := b.lookup(t, a.id)
	c.post("friends", fmt.Sprintf(`{"profileKey":%q,"action":"show"}`, a.id)).expect(t, false)
	a.social("friends", map[string]any{"action": "show", "peer": b.id}).expect(t, false)
	if !reflect.DeepEqual(before, b.lookup(t, a.id)) {
		t.Fatal("invalid settings changed visibility")
	}
}

func TestSocialChatPrivacyReplayAndRetention(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TABLE_DATA", dir)
	u, h := testServerHub(t)
	advanceClock(h, 0)
	a, b, c := makeSocialPlayer(t, u, "Alpha"), makeSocialPlayer(t, u, "Bravo"), makeSocialPlayer(t, u, "Charlie")
	ch := makeFriends(t, a, b)
	other := makeFriends(t, a, c)
	const note = "test-private-sentinel-Личные карты 🂡"
	req := deviceKey()[:32]
	for _, bad := range []string{" ", "<\n>", "A\u202eB", strings.Repeat("x", 241)} {
		a.say(b.id, ch, req, bad).expect(t, false)
	}
	a.say(b.id, other, req, note).expect(t, false)
	c.say(a.id, ch, req, note).expect(t, false)
	c.read(b.id, ch).expect(t, false)
	if d := a.read(b.id, ch).expect(t, true); len(d["messages"].([]any)) != 0 {
		t.Fatal("rejected text retained")
	}
	reply := a.say(b.id, ch, req, note).expect(t, true)
	again := a.say(b.id, ch, req, note).expect(t, true)
	if !reflect.DeepEqual(reply, again) {
		t.Fatal("message was duplicated")
	}
	a.say(b.id, ch, req, "different").expect(t, false)
	if b.lookup(t, a.id)["unread"] != 1.0 || a.lookup(t, b.id)["unread"] != 0.0 {
		t.Fatal("incorrect unread count")
	}
	got := b.read(a.id, ch).expect(t, true)
	messages := got["messages"].([]any)
	if len(messages) != 1 {
		t.Fatal("missing or duplicate chat message")
	}
	line := messages[0].(map[string]any)
	if line["text"] != note || line["mine"] != false || len(line) != 4 || strings.Contains(fmt.Sprint(line), req) {
		t.Fatal("wrong message projection")
	}
	b.social("messages", map[string]any{"peer": a.id, "channel": ch, "seen": line["id"]}).expect(t, true)
	if b.lookup(t, a.id)["unread"] != 0.0 {
		t.Fatal("unread stayed set")
	}
	for _, d := range []map[string]any{c.read(a.id, other).expect(t, true), c.contacts("list", "").expect(t, true), a.contacts("list", "").expect(t, true), profileAt(t, b.testSeat, b.key)} {
		body := fmt.Sprint(d)
		if strings.Contains(body, note) || strings.Contains(body, a.key) || strings.Contains(body, b.key) || strings.Contains(body, req) {
			t.Fatal("secret leaked across views")
		}
	}
	files, err := os.ReadDir(dir)
	if err != nil || len(files) < 2 {
		t.Fatal("missing persistent data")
	}
	for _, f := range files {
		data, err := os.ReadFile(filepath.Join(dir, f.Name()))
		if err != nil || bytes.Contains(data, []byte(note)) || bytes.Contains(data, []byte(a.key)) || bytes.Contains(data, []byte(b.key)) || bytes.Contains(data, []byte(ch)) {
			t.Fatal("private message or credential persisted")
		}
	}
	advanceClock(h, 24*time.Hour-time.Second)
	if len(b.read(a.id, ch).expect(t, true)["messages"].([]any)) != 1 {
		t.Fatal("expired early")
	}
	advanceClock(h, time.Second)
	if len(b.read(a.id, ch).expect(t, true)["messages"].([]any)) != 0 {
		t.Fatal("chat survived expiry")
	}
}

func TestContactStorageVersion(t *testing.T) {
	dir := t.TempDir()
	profiles := profileBook{file: filepath.Join(dir, "players-v1.json")}
	s, err := loadSocial(profiles)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.persist(s.book); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "contacts-v1.json"))
	var file struct {
		Version int `json:"version"`
	}
	if err != nil || json.Unmarshal(raw, &file) != nil || file.Version != 1 {
		t.Error("new contact file must identify schema 1")
	}
	if _, err := loadSocial(profiles); err != nil {
		t.Fatal("new contact file cannot be reopened")
	}
	for _, prefix := range []string{"", `"version":0,`, `"version":2,`, `"version":"1",`,
		`"version":2,"version":1,`, `"version":2,"Version":1,`, `"version":1,"extra":false,`} {
		damaged := []byte("{" + prefix + `"links":{},"visible":{}}`)
		if err := os.WriteFile(s.path, damaged, 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := loadSocial(profiles); err == nil {
			t.Errorf("accepted invalid contacts schema with %s", prefix)
		}
		if after, err := os.ReadFile(s.path); err != nil || !bytes.Equal(after, damaged) {
			t.Fatal("a rejected contact file must stay untouched")
		}
	}
}

func TestContactStorageRejectsAmbiguousRecords(t *testing.T) {
	dir := t.TempDir()
	profiles := profileBook{
		file:    filepath.Join(dir, "players-v1.json"),
		entries: map[string]profile{"a": {ID: "AAAAAAAAAAAA"}, "b": {ID: "BBBBBBBBBBBB"}},
	}
	path := filepath.Join(dir, "contacts-v1.json")
	const edge = `"AAAAAAAAAAAA:BBBBBBBBBBBB":{"by":"AAAAAAAAAAAA","to":"BBBBBBBBBBBB","kind":"block"}`
	const visible = `"AAAAAAAAAAAA":true`
	const document = `{"version":1,"links":{%s},"visible":{%s}}`
	if err := os.WriteFile(path, []byte(fmt.Sprintf(document, edge, visible)), 0600); err != nil {
		t.Fatal(err)
	}
	valid, err := loadSocial(profiles)
	if err != nil || !valid.book.Visible["AAAAAAAAAAAA"] || valid.book.Links["AAAAAAAAAAAA:BBBBBBBBBBBB"].Kind != "block" {
		t.Fatal("the unambiguous original format must still load")
	}
	for _, tc := range []struct{ name, links, visible string }{
		{"link", edge + "," + strings.Replace(edge, "block", "friend", 1), visible},
		{"escaped_link", edge + "," + strings.Replace(edge, "A", `\u0041`, 1), visible},
		{"visibility", edge, `"AAAAAAAAAAAA":false,` + visible},
		{"escaped_visibility", edge, visible + "," + strings.Replace(visible, "A", `\u0041`, 1)},
		{"relationship", strings.Replace(edge, `"kind":"block"`, `"kind":"block","kind":"friend"`, 1), visible},
		{"case_kind", strings.Replace(edge, `"kind":"block"`, `"kind":"block","KiNd":"friend"`, 1), visible},
		{"case_by", strings.Replace(edge, `"by"`, `"BY":"BBBBBBBBBBBB","by"`, 1), visible},
		{"case_to", strings.Replace(edge, `"to"`, `"To":"AAAAAAAAAAAA","to"`, 1), visible},
	} {
		t.Run(tc.name, func(t *testing.T) {
			damaged := []byte(fmt.Sprintf(document, tc.links, tc.visible))
			if err := os.WriteFile(path, damaged, 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := loadSocial(profiles); err == nil {
				t.Error("accepted a duplicate field in the contact file")
			}
			if after, err := os.ReadFile(path); err != nil || !bytes.Equal(after, damaged) {
				t.Fatal("a rejected contact file must stay untouched")
			}
		})
	}
}

func TestSocialBlockAndRestart(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TABLE_DATA", dir)
	u := testServer(t)
	a, b, c := makeSocialPlayer(t, u, "North"), makeSocialPlayer(t, u, "West"), makeSocialPlayer(t, u, "East")
	ch := makeFriends(t, a, b)
	a.say(b.id, ch, deviceKey()[:32], "sample").expect(t, true)
	a.contacts("show", "").expect(t, true)
	a.contacts("block", b.id).expect(t, true)
	if a.lookup(t, b.id)["relation"] != "blocked" || b.lookup(t, a.id) != nil {
		t.Fatal("blocked edge leaked or not retained")
	}
	b.contacts("request", a.id).expect(t, false)
	b.contacts("unblock", a.id).expect(t, false)
	b.read(a.id, ch).expect(t, false)
	a.say(b.id, ch, deviceKey()[:32], "blocked").expect(t, false)
	b.contacts("block", a.id).expect(t, true)
	a.contacts("unblock", b.id).expect(t, true)
	a.contacts("request", b.id).expect(t, false)
	b.contacts("unblock", a.id).expect(t, true)
	fresh := makeFriends(t, b, a)
	if fresh == ch || len(b.read(a.id, fresh).expect(t, true)["messages"].([]any)) != 0 {
		t.Fatal("old history restored")
	}
	a.say(b.id, ch, deviceKey()[:32], "stale send").expect(t, false)
	a.say(b.id, fresh, deviceKey()[:32], "memory only").expect(t, true)
	a.contacts("block", c.id).expect(t, true)
	restored := testServer(t)
	a.testSeat = testClient(t, restored)
	b.testSeat = testClient(t, restored)
	c.testSeat = testClient(t, restored)
	if a.contacts("list", "").expect(t, true)["visible"] != true || a.lookup(t, c.id)["relation"] != "blocked" {
		t.Fatal("lost preferences or block")
	}
	restoredCh := a.lookup(t, b.id)["channel"].(string)
	if restoredCh == fresh || len(a.read(b.id, restoredCh).expect(t, true)["messages"].([]any)) != 0 {
		t.Fatal("old session survived restart")
	}
	c.contacts("request", a.id).expect(t, false)
	a.contacts("remove", b.id).expect(t, true)
	if b.lookup(t, a.id) != nil {
		t.Fatal("removal left remote contact")
	}
	b.read(a.id, restoredCh).expect(t, false)
}
