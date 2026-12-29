package main

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func deviceKey() string {
	var b [32]byte
	rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func profileAt(t *testing.T, c testSeat, key string) map[string]any {
	t.Helper()
	return c.post("profile", fmt.Sprintf(`{"profileKey":%q}`, key)).expect(t, true)
}

func registerAt(t *testing.T, c testSeat, key, nick string) map[string]any {
	t.Helper()
	v := c.post("profile", fmt.Sprintf(`{"profileKey":%q,"nick":%q}`, key, nick)).expect(t, true)
	if v["nick"] != nick || !playerID.MatchString(v["id"].(string)) || len(v) != 11 || strings.Contains(fmt.Sprint(v), key) {
		t.Fatal("incorrect public identity")
	}
	return v
}

func TestProfileOwnershipAndPersistence(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TABLE_DATA", dir)
	u := testServer(t)
	c := testClient(t, u)
	key := deviceKey()
	refusedVote(t, c.post("profile", fmt.Sprintf(`{"profileKey":%q}`, key)), "profile_missing")
	for _, bad := range []string{"", "_", "<run>", "  Стас", "Я\nЯ", strings.Repeat("Ф", 17)} {
		c.post("profile", fmt.Sprintf(`{"profileKey":%q,"nick":%q}`, key, bad)).expect(t, false)
	}
	for _, extra := range []string{`"nick":"ok","Nick":"fake"`, `"rating":3000`, `"nick":null`, `"id":"fake"`} {
		c.post("profile", fmt.Sprintf(`{"profileKey":%q,%s}`, key, extra)).expect(t, false)
	}
	user := registerAt(t, c, key, "Алёна")
	byID := fmt.Sprintf(`{"profileKey":%q,"nick":"wrong"}`, user["id"])
	c.post("profile", byID).expect(t, false)
	renamed := registerAt(t, c, key, "Алёна-1")
	if renamed["id"] != user["id"] || renamed["rating"] != 1200.0 {
		t.Fatal("rename reset identity")
	}
	raw, err := os.ReadFile(filepath.Join(dir, "players-v1.json"))
	if err != nil || bytes.Contains(raw, []byte(key)) {
		t.Fatal("missing or unprotected profile")
	}
	other := testClient(t, testServer(t))
	if !reflect.DeepEqual(profileAt(t, other, key), renamed) {
		t.Fatal("lost profile after restarting the service")
	}
	if err = os.WriteFile(filepath.Join(dir, "players-v1.json"), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = loadProfiles(dir); err == nil {
		t.Fatal("damaged player file accepted")
	}
}

func TestProfilePollingCannotHoldAbandonedSeat(t *testing.T) {
	for _, seats := range []int{2, 3} {
		url, h := testServerHub(t)
		advanceClock(h, 0)
		a, b := testClient(t, url), testClient(t, url)
		ka, kb := deviceKey(), deviceKey()
		registerAt(t, a, ka, "Host")
		registerAt(t, b, kb, "Guest")
		room := a.post("create", fmt.Sprintf(`{"seats":%d,"profileKey":%q}`, seats, ka)).expect(t, true)
		advanceClock(h, roomIdleLimit-time.Minute)
		seat := b.post("join", fmt.Sprintf(`{"room":%q,"profileKey":%q}`, room["room"], kb)).expect(t, true)
		b.token = seat["token"].(string)
		advanceClock(h, roomIdleLimit-time.Minute)
		b.post("lobby", "{}").expect(t, true)
		if seats == 2 {
			b.post("view", "{}").expect(t, true)
		}
		fresh := testClient(t, url)
		body := fmt.Sprintf(`{"profileKey":%q}`, kb)
		fresh.post("resume", body).expect(t, true)
		advanceClock(h, time.Minute)
		refusedVote(t, b.post("lobby", "{}"), "invalid_session")
		if fresh.post("resume", body).expect(t, true)["active"] != false {
			t.Fatal("reading a stale room kept the profile busy")
		}
		fresh.post("create", fmt.Sprintf(`{"seats":3,"profileKey":%q}`, kb)).expect(t, true)
	}
}

func TestInviteScopeAndConcurrentAdmission(t *testing.T) {
	url, h := testServerHub(t)
	a, b, c := testClient(t, url), testClient(t, url), testClient(t, url)
	ka, kb, kc := deviceKey(), deviceKey(), deviceKey()
	host := registerAt(t, a, ka, "Игрок")
	registerAt(t, b, kb, "Игрок")
	registerAt(t, c, kc, "Запас")
	res := a.post("create", fmt.Sprintf(`{"seats":3,"profileKey":%q}`, ka)).expect(t, true)
	a.token = res["token"].(string)
	code := res["room"].(string)
	before := a.post("lobby", "{}").expect(t, true)
	b.post("join", fmt.Sprintf(`{"room":%q}`, code)).expect(t, false)
	b.post("join", fmt.Sprintf(`{"room":%q,"profileKey":%q}`, code, ka)).expect(t, false)
	for _, invalid := range []string{"unsupported", strings.Repeat("A", 30)} {
		c.post("join", fmt.Sprintf(`{"invite":%q,"profileKey":%q}`, invalid, kc)).expect(t, false)
	}
	if !reflect.DeepEqual(before, a.post("lobby", "{}").expect(t, true)) {
		t.Fatal("invalid invitation consumed a seat")
	}
	issue := func() string { return a.post("invite", "{}").expect(t, true)["invite"].(string) }
	form := func(ticket, key string) string {
		return fmt.Sprintf(`{"invite":%q,"request":%q,"profileKey":%q}`, ticket, key[:32], key)
	}
	first, second := issue(), issue()
	a.post("revoke", "{}").expect(t, true)
	b.post("join", form(first, kb)).expect(t, false)
	c.post("join", form(second, kc)).expect(t, false)
	stale := issue()
	advanceClock(h, inviteTTL)
	b.post("join", form(stale, kb)).expect(t, false)
	earlier, live := issue(), issue()
	refusedVote(t, a.post("invite", "{}"), "invite_limit")
	replies := make(chan testReply, 2)
	for range 2 {
		go func() { replies <- b.post("join", form(live, kb)) }()
	}
	entry := (<-replies).expect(t, true)
	if !reflect.DeepEqual(entry, (<-replies).expect(t, true)) {
		t.Fatal("retry changed seat")
	}
	fresh := testClient(t, url)
	byKey := func(key string) string { return fmt.Sprintf(`{"profileKey":%q}`, key) }
	if !reflect.DeepEqual(entry, fresh.post("resume", byKey(kb)).expect(t, true)) {
		t.Fatal("lost seat after invite")
	}
	if !reflect.DeepEqual(map[string]any{"active": false}, fresh.post("resume", byKey(kc)).expect(t, true)) {
		t.Fatal("another device recovered the seat")
	}
	fresh.post("resume", byKey(host["id"].(string))).expect(t, false)
	fresh.post("resume", byKey(live)).expect(t, false)
	fresh.versions.Set(rulesHeader, "2")
	assertUpgrade(t, fresh.post("resume", byKey(kb)), "rules_mismatch")
	b.token = entry["token"].(string)
	b.post("invite", "{}").expect(t, false)
	c.post("join", form(live, kc)).expect(t, false)
	c.post("join", form(earlier, kc)).expect(t, true)
	a.post("invite", "{}").expect(t, false)
	for _, client := range []testSeat{a, b} {
		out := client.post("view", "{}").expect(t, true)
		players := out["players"].([]any)
		if len(players) != 3 || !reflect.DeepEqual(players[0], host) {
			t.Fatal("public profile missing")
		}
		state := out["state"].(map[string]any)
		names := state["names"].([]any)
		if names[0] == names[1] || names[2] != "Запас" {
			t.Fatal("duplicate nicknames are ambiguous")
		}
		fields := fmt.Sprint(out)
		for _, value := range []string{ka, kb, kc, live, a.token, b.token, digest(ka), digest(kb)} {
			if strings.Contains(fields, value) {
				t.Fatal("sensitive admission data exposed")
			}
		}
	}
}

func TestMixedTableAndHumanBallots(t *testing.T) {
	url, h := testServerHub(t)
	c := testClient(t, url)
	key := deviceKey()
	registerAt(t, c, key, "Леонид")
	for _, bad := range []string{"[-2]", "[4]", "[null]", "[0,1,2,3,1,2]", "[0.1]", "false"} {
		c.post("create", fmt.Sprintf(`{"profileKey":%q,"seats":6,"bots":%s}`, key, bad)).expect(t, false)
	}
	host := c.post("create", fmt.Sprintf(`{"profileKey":%q,"seats":6,"bots":[-1,0,1,2,3]}`, key)).expect(t, true)
	c.token = host["token"].(string)
	lobby := c.post("lobby", "{}").expect(t, true)
	if lobby["humans"] != 1.0 || lobby["members"] != 6.0 || !reflect.DeepEqual(lobby["levels"], []any{0.0, 0.0, 1.0, 2.0, 3.0}) {
		t.Fatal("mixed lobby incorrect")
	}
	first := c.post("view", "{}").expect(t, true)
	board := first["state"].(map[string]any)
	if board["humans"] != 1.0 || len(board["balances"].([]any)) != 6 || board["viewer"] != 0.0 {
		t.Fatal("wrong mixed projection")
	}
	if game, ok := board["game"].(map[string]any); ok && game["actor"] != 0.0 {
		t.Fatal("bot never yielded")
	}
	if board["closed"] == true {
		t.Fatal("closed game at creation")
	}
	c.post("propose", `{"rev":1,"generation":0,"kind":"pause"}`).expect(t, true)
	control := controlAt(t, c)
	if control["vote"] != nil || control["pausedMs"].(float64) <= 0 {
		t.Fatal("only human cannot pause")
	}
	advanceClock(h, 91*time.Second)
	control = controlAt(t, c)
	c.post("propose", fmt.Sprintf(`{"rev":1,"generation":%.0f,"kind":"end"}`, control["generation"])).expect(t, true)
	if profileAt(t, c, key)["botPlayed"] != 0.0 {
		t.Fatal("early finish was rated")
	}
}

func TestProfileStartRejectsReboundGuest(t *testing.T) {
	u, h := testServerHub(t)
	a, b, c := testClient(t, u), testClient(t, u), testClient(t, u)
	keys := []string{deviceKey(), deviceKey(), deviceKey()}
	registerAt(t, a, keys[0], "Ведущий")
	registerAt(t, b, keys[1], "Первый")
	registerAt(t, c, keys[2], "Второй")
	seat := a.post("create", fmt.Sprintf(`{"seats":2,"profileKey":%q}`, keys[0])).expect(t, true)
	code := seat["room"].(string)
	a.token = seat["token"].(string)
	// Commit the engine start as if its reply and the first confirmation
	// had both been lost before the lobby admitted the last guest.
	h.Lock()
	r := h.rooms[code]
	startID := r.id
	name := r.names[1]
	r.names[1] = "Первый"
	err := h.startGame(r)
	confirmed := h.confirmStart(r)
	r.names[1] = name
	h.Unlock()
	if err != nil || !confirmed {
		t.Fatal("failed to stage committed start")
	}
	req := fmt.Sprintf(`{"room":%q,"profileKey":%q}`, code, keys[2])
	result := c.post("join", req)
	if result.status != 503 || result.body["error"] != "engine_unavailable" {
		t.Fatal("accepted another guest's committed start")
	}
	if a.post("lobby", "{}").expect(t, true)["members"] != 1.0 {
		t.Fatal("ambiguous response left a seat allocated")
	}
	h.Lock()
	rotated := r.id != startID
	h.Unlock()
	if !rotated {
		t.Fatal("last guest can still reuse the previous start event")
	}
	c.token = c.post("join", req).expect(t, true)["token"].(string)
	_, state := mobileState(t, c)
	if state.Names[1] != "Второй" {
		t.Fatal("stale name leaked into a different admission")
	}
}

func TestProfileWriteFailureDoesNotPublishPartialResult(t *testing.T) {
	dir := t.TempDir()
	book, err := loadProfiles(dir)
	if err != nil {
		t.Fatal(err)
	}
	book.entries[digest("a")] = profile{ID: "ABCDEFGHJKLA", Nick: "Пётр", Rating: 1200, Friendly: 1200, Practice: 1200}
	book.entries[digest("b")] = profile{ID: "ABCDEFGHJKLB", Nick: "Лилия", Rating: 1200, Friendly: 1200, Practice: 1200}
	h := &hub{book: book}
	r := &room{id: rand.Text(), seats: 2, random: true, owners: [6]string{digest("a"), digest("b")}}
	original := h.book.file
	h.book.file = filepath.Join(dir, "no-dir", "fail")
	if h.settle(r, []int{1, -1}) == nil || h.book.entries[digest("a")].Played != 0 {
		t.Fatal("partial result committed")
	}
	h.book.file = original
	if err = h.settle(r, []int{1, -1}); err != nil {
		t.Fatal(err)
	}
	if err = h.settle(r, []int{1, -1}); err != nil {
		t.Fatal(err)
	}
	fresh, err := loadProfiles(dir)
	if err != nil || fresh.entries[digest("a")].Wins != 1 || fresh.entries[digest("a")].Rating <= 1200 || fresh.entries[digest("b")].Rating >= 1200 {
		t.Fatal("won against peer without a recorded result")
	}
}

func TestPendingSettlementReplaysOnceAfterRestart(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TABLE_DATA", dir)
	book, err := loadProfiles(dir)
	if err != nil {
		t.Fatal(err)
	}
	a, b := deviceKey(), deviceKey()
	err = book.save(map[string]profile{
		digest(a): {ID: "ABCDEFGHJKLA", Nick: "Ada", Rating: 1200, Friendly: 1200, Practice: 1200},
		digest(b): {ID: "ABCDEFGHJKLB", Nick: "Bea", Rating: 1200, Friendly: 1200, Practice: 1200},
	})
	if err != nil {
		t.Fatal(err)
	}
	r := &room{id: rand.Text(), seats: 2, random: true, owners: [6]string{digest(a), digest(b)}}
	h := &hub{book: book}
	h.book.file = filepath.Join(dir, "absent", "players-v1.json")
	if h.settle(r, []int{1, -1}) == nil {
		t.Fatal("profile write unexpectedly succeeded")
	}
	journal, err := os.ReadFile(book.journal)
	if err != nil || !bytes.Contains(journal, []byte(r.id)) ||
		bytes.Contains(journal, []byte(a)) || bytes.Contains(journal, []byte(b)) {
		t.Fatal("missing or unprotected pending result")
	}
	for _, phase := range []string{"before profile replacement", "after profile replacement"} {
		// On the second startup, simulate a crash between the rename and unlink.
		if phase == "after profile replacement" {
			if err := os.WriteFile(book.journal, journal, 0600); err != nil {
				t.Fatal(err)
			}
		}
		client := testClient(t, testServer(t))
		disk, err := loadProfiles(dir)
		if err != nil || disk.entries[digest(a)].Played != 1 || disk.entries[digest(a)].Wins != 1 ||
			disk.entries[digest(b)].Played != 1 || disk.entries[digest(b)].Wins != 0 {
			t.Fatalf("incorrect startup recovery %s: %v", phase, err)
		}
		if _, err := os.Stat(book.journal); !os.IsNotExist(err) {
			t.Fatal("journal not retired after successful replay")
		}
		if profileAt(t, client, a)["played"] != 1.0 || profileAt(t, client, b)["played"] != 1.0 {
			t.Fatal("server published different totals from disk")
		}
	}
	// A stale journal must not overwrite progress made since that game.
	fresh, err := loadProfiles(dir)
	if err != nil {
		t.Fatal(err)
	}
	p := fresh.entries[digest(a)]
	p.Nick = "Renamed"
	fresh.entries[digest(a)] = p
	if err := fresh.save(fresh.entries); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(book.journal, journal, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadProfiles(dir); err == nil {
		t.Fatal("stale journal would replace a changed profile")
	}
}

func TestPendingResultOutlivesExpiredRoomAndBothWriteFailures(t *testing.T) {
	expectRecoveryLog(t)("profile settlement still pending")
	dir := t.TempDir()
	book, err := loadProfiles(dir)
	if err != nil {
		t.Fatal(err)
	}
	key := digest(deviceKey())
	person := profile{ID: "ABCDEFGHJKLA", Nick: "Ada", Rating: 1200, Friendly: 1200, Practice: 1200}
	if err := book.save(map[string]profile{key: person}); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	r := &room{id: rand.Text(), code: "111111", activeAt: now, seats: 2, levels: []int{1}, owners: [6]string{key}}
	h := &hub{book: book, rooms: map[string]*room{r.code: r}, now: func() time.Time { return now }}
	h.book.file = filepath.Join(dir, "absent", "players-v1.json")
	h.book.journal = filepath.Join(dir, "absent", "pending-results-v1.json")
	if err := h.settle(r, []int{1, -1}); err == nil || !h.book.unlogged {
		t.Fatal("double failure incorrectly treated as durable")
	}
	h.book.journal = book.journal
	now = now.Add(closedIdleLimit)
	h.expireIdle()
	if len(h.rooms) != 0 || !h.active(key) || h.book.entries[key] != person {
		t.Fatal("room must expire without releasing or changing the pending profile")
	}
	disk, err := loadProfiles(dir)
	if err != nil || len(disk.pending) != 1 || disk.entries[key] != person {
		t.Fatal("journal was not retried independently of the profile write")
	}
	h.book.file = book.file
	now = now.Add(time.Minute)
	h.expireIdle()
	disk, err = loadProfiles(dir)
	if err != nil || h.active(key) || len(disk.pending) != 0 || disk.entries[key].BotPlayed != 1 ||
		disk.entries[key].BotWins != 1 || disk.entries[key].Played != 0 {
		t.Fatal("practice result did not survive expired room")
	}
}
