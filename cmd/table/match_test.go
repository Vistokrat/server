package main

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func searchForm(key string, seats int, bots bool) string {
	return fmt.Sprintf(`{"profileKey":%q,"request":%q,"seats":%d,"bots":%t}`, key, key[:32], seats, bots)
}

func cancelForm(key string) string {
	return fmt.Sprintf(`{"profileKey":%q,"request":%q}`, key, key[:32])
}

func TestMatchSearchCancellationAndBotConsent(t *testing.T) {
	u, h := testServerHub(t)
	advanceClock(h, 0)
	a, b := testClient(t, u), testClient(t, u)
	ka, kb := deviceKey(), deviceKey()
	registerAt(t, a, ka, "Сергей")
	registerAt(t, b, kb, "Светлана")
	h.Lock()
	person := h.book.entries[digest(kb)]
	person.Practice = 1710
	person.BotPlayed = 30
	h.book.entries[digest(kb)] = person
	h.Unlock()
	for _, pair := range []struct {
		c    testSeat
		key  string
		fill bool
	}{{a, ka, false}, {b, kb, true}} {
		r := pair.c.post("match", searchForm(pair.key, 3, pair.fill)).expect(t, true)
		if r["waiting"] != true {
			t.Fatal("missing initial search status")
		}
	}
	a.post("create", fmt.Sprintf(`{"profileKey":%q,"seats":3}`, ka)).expect(t, false)
	b.post("match", searchForm(kb, 3, false)).expect(t, false)
	advanceClock(h, fillDelay-time.Millisecond)
	if b.post("match", searchForm(kb, 3, true)).expect(t, true)["waiting"] != true {
		t.Fatal("bots added too early")
	}
	advanceClock(h, time.Millisecond)
	admission := b.post("match", searchForm(kb, 3, true)).expect(t, true)
	if !reflect.DeepEqual(admission, b.post("cancel", cancelForm(kb)).expect(t, true)) {
		t.Fatal("cancel lost an allocated seat")
	}
	b.token = admission["token"].(string)
	l := b.post("lobby", "{}").expect(t, true)
	if l["humans"] != 1.0 || !reflect.DeepEqual(l["levels"], []any{3.0, 3.0}) {
		t.Fatal("unexpected automatic bot selection")
	}
	if b.post("view", "{}").expect(t, true)["rated"] != false {
		t.Fatal("bot game counted as ranked")
	}
	a.post("join", fmt.Sprintf(`{"room":%q,"profileKey":%q}`, l["room"], ka)).expect(t, false)
	if a.post("match", searchForm(ka, 3, false)).expect(t, true)["waiting"] != true {
		t.Fatal("nonconsenting human was assigned to bots")
	}
	a.post("cancel", cancelForm(ka)).expect(t, true)
	a.post("cancel", cancelForm(ka)).expect(t, true)
	refusedVote(t, a.post("match", searchForm(ka, 3, false)), "cancelled")
	a.post("create", fmt.Sprintf(`{"profileKey":%q,"seats":3}`, ka)).expect(t, true)
}

func TestSearchRequiresBothWaitsAndSameCapacity(t *testing.T) {
	u, h := testServerHub(t)
	advanceClock(h, 0)
	a, b, c := testClient(t, u), testClient(t, u), testClient(t, u)
	ka, kb, kc := deviceKey(), deviceKey(), deviceKey()
	registerAt(t, a, ka, "Ada")
	registerAt(t, b, kb, "Eva")
	registerAt(t, c, kc, "Lara")
	h.Lock()
	p := h.book.entries[digest(kb)]
	p.Rating = 1500
	h.book.entries[digest(kb)] = p
	h.Unlock()
	if a.post("match", searchForm(ka, 2, false)).expect(t, true)["waiting"] != true {
		t.Fatal("unexpected first match")
	}
	if c.post("match", searchForm(kc, 3, false)).expect(t, true)["waiting"] != true {
		t.Fatal("mixed capacities")
	}
	advanceClock(h, 12*time.Second)
	if b.post("match", searchForm(kb, 2, false)).expect(t, true)["waiting"] != true {
		t.Fatal("newcomer forced into widened window")
	}
	advanceClock(h, 10*time.Second)
	matched := a.post("match", searchForm(ka, 2, false)).expect(t, true)
	seat := b.post("match", searchForm(kb, 2, false)).expect(t, true)
	if matched["room"] == nil || seat["room"] != matched["room"] || seat["seat"] == matched["seat"] {
		t.Fatal("matching did not widen with waiting time")
	}
	if !reflect.DeepEqual(matched, a.post("match", searchForm(ka, 2, false)).expect(t, true)) {
		t.Fatal("retry allocated another room")
	}
	a.token = matched["token"].(string)
	a.post("invite", "{}").expect(t, false)
	if a.post("view", "{}").expect(t, true)["rated"] != true {
		t.Fatal("human queue not rated")
	}
	advanceClock(h, queueTTL)
	c.post("create", fmt.Sprintf(`{"profileKey":%q,"seats":2}`, kc)).expect(t, true)
}

func mobileState(t *testing.T, c testSeat) (int, testView) {
	t.Helper()
	raw := c.post("view", "{}").expect(t, true)
	var state testView
	bytes, err := json.Marshal(raw["state"])
	if err != nil || json.Unmarshal(bytes, &state) != nil {
		t.Fatal("invalid game")
	}
	return int(raw["rev"].(float64)), state
}

func TestMatchFindsFullHumanGroupBeforeBots(t *testing.T) {
	u, h := testServerHub(t)
	advanceClock(h, 0)
	clients := make([]testSeat, 4)
	keys := make([]string, len(clients))
	for i, rating := range []int{1200, 1100, 1600, 1600} {
		c, key := testClient(t, u), deviceKey()
		clients[i], keys[i] = c, key
		registerAt(t, c, key, fmt.Sprintf("User%d", i))
		h.Lock()
		p := h.book.entries[digest(key)]
		p.Rating = rating
		h.book.entries[digest(key)] = p
		h.Unlock()
		if c.post("match", searchForm(key, 3, true)).expect(t, true)["waiting"] != true {
			t.Fatal("queue widened before both sides waited")
		}
	}
	advanceClock(h, fillDelay)
	entry := clients[0].post("match", searchForm(keys[0], 3, true)).expect(t, true)
	clients[0].token = entry["token"].(string)
	lobby := clients[0].post("lobby", "{}").expect(t, true)
	if lobby["humans"] != 3.0 || len(lobby["levels"].([]any)) != 0 ||
		clients[0].post("view", "{}").expect(t, true)["rated"] != true {
		t.Fatal("bot selected despite a compatible group of three humans")
	}
	for _, i := range []int{2, 3} {
		if clients[i].post("match", searchForm(keys[i], 3, true)).expect(t, true)["room"] != entry["room"] {
			t.Fatal("incompatible group or lost admission")
		}
	}
	result := clients[1].post("cancel", cancelForm(keys[1])).expect(t, true)
	if result["ok"] != true {
		t.Fatal("incompatible player consumed a seat")
	}
}

func ratedTable(t *testing.T, u string) ([]string, []testSeat) {
	t.Helper()
	keys := []string{deviceKey(), deviceKey(), deviceKey()}
	seats := make([]testSeat, len(keys))
	for i, k := range keys {
		c := testClient(t, u)
		registerAt(t, c, k, fmt.Sprintf("User%d", i))
		c.post("match", searchForm(k, 3, false)).expect(t, true)
	}
	for _, k := range keys {
		c := testClient(t, u)
		r := c.post("match", searchForm(k, 3, false)).expect(t, true)
		c.token = r["token"].(string)
		seats[int(r["seat"].(float64))] = c
	}
	return keys, seats
}

func playRatedDeal(t *testing.T, seats []testSeat, last func(testSeat, int, string)) {
	t.Helper()
	steps := []string{"bid:0", "pass", "pass", "take", "discard", "order:16", "pass", "pass"}
	for i, id := range steps {
		rev, state := mobileState(t, seats[0])
		if state.Game == nil {
			t.Fatalf("missing actor for %s", id)
		}
		actor := state.Game.Actor
		if id == "discard" {
			_, actorState := mobileState(t, seats[actor])
			hand := actorState.Game.Hand
			id = fmt.Sprintf("discard:%d:%d", hand[0], hand[11])
		}
		body := fmt.Sprintf(`{"rev":%d,"id":%q}`, rev, id)
		if i == len(steps)-1 && last != nil {
			last(seats[actor], rev, body)
			return
		}
		checkMutation(t, seats[actor].post("act", body), rev+1)
	}
}

func TestRatedGameCommitsExactlyOnce(t *testing.T) {
	t.Setenv("TABLE_DATA", t.TempDir())
	keys, seats := ratedTable(t, testServer(t))
	for deal := 1; deal <= 6; deal++ {
		playRatedDeal(t, seats, nil)
		rev, state := mobileState(t, seats[0])
		if state.Closed {
			for _, c := range seats {
				for range 2 {
					_, outcome := mobileState(t, c)
					if !reflect.DeepEqual(outcome.Balances, state.Balances) {
						t.Fatal("balances diverged")
					}
				}
				c.post("next", fmt.Sprintf(`{"rev":%d}`, rev)).expect(t, false)
			}
			second := testClient(t, testServer(t))
			for _, k := range keys {
				user := profileAt(t, second, k)
				if user["played"] != 1.0 || user["friendPlayed"] != 0.0 || user["botPlayed"] != 0.0 {
					t.Fatal("wrong number or category of results")
				}
			}
			return
		}
		checkMutation(t, seats[0].post("next", fmt.Sprintf(`{"rev":%d}`, rev)), rev+1)
	}
	t.Fatal("rated pool did not close")
}

// These serial fault-injection tests must account for every recovery warning.
// Compare the complete stream without exposing unexpected server data.
func expectRecoveryLog(t *testing.T) func(string) {
	t.Helper()
	output, flags := log.Writer(), log.Flags()
	var got, want strings.Builder
	log.SetFlags(0)
	log.SetOutput(&got)
	t.Cleanup(func() {
		log.SetOutput(output)
		log.SetFlags(flags)
		if got.String() != want.String() {
			t.Error("missing, reordered or unexpected recovery warning")
		}
	})
	return func(line string) { want.WriteString(line + "\n") }
}

func TestRatedSettlementRecoversWithoutView(t *testing.T) {
	expectRecoveryLog(t)("post-move view unavailable; retry scheduled")
	dir := t.TempDir()
	t.Setenv("TABLE_DATA", dir)
	u, h := testServerHub(t)
	advanceClock(h, 0)
	keys, seats := ratedTable(t, u)
	h.Lock()
	original := h.book.file
	table := h.players[seats[0].token].table
	h.Unlock()
	for deal := 1; deal <= 6; deal++ {
		playRatedDeal(t, seats, func(actor testSeat, rev int, body string) {
			h.Lock()
			h.book.file = filepath.Join(dir, "absent", "players-v1.json")
			h.Unlock()
			checkMutation(t, actor.post("act", body), rev+1)
		})
		// Query Rust directly. A /view here would mask the missing retry.
		h.Lock()
		view, _, err := h.call(table.rules.edition, map[string]any{"op": "table", "game": table.id, "seat": 0})
		h.Unlock()
		if err != nil || view.State == nil {
			t.Fatal("missing engine result")
		}
		if view.State.Closed {
			break
		}
		h.Lock()
		h.book.file = original
		h.Unlock()
		checkMutation(t, seats[0].post("next", fmt.Sprintf(`{"rev":%d}`, view.Rev)), int(view.Rev)+1)
		if deal == 6 {
			t.Fatal("rated pool did not close")
		}
	}
	assertPlayed := func(want int) {
		t.Helper()
		disk, err := loadProfiles(dir)
		if err != nil {
			t.Fatal(err)
		}
		for _, k := range keys {
			p, found := disk.entries[digest(k)]
			if !found || p.Played != want || p.FriendPlayed != 0 || p.BotPlayed != 0 {
				t.Fatalf("persisted games = %d, want %d", p.Played, want)
			}
		}
	}
	assertPlayed(0)
	advanceClock(h, roomIdleLimit)
	h.Lock()
	h.book.file = original
	h.expireIdle()
	h.expireIdle()
	remaining := len(h.rooms)
	h.Unlock()
	if remaining != 0 {
		t.Fatal("expired room retained after recovery")
	}
	assertPlayed(1)
}

func TestUnresolvedFinalProjection(t *testing.T) {
	for _, mode := range []string{"sweep", "shutdown"} {
		t.Run(mode, func(t *testing.T) {
			expectWarning := expectRecoveryLog(t)
			dir := t.TempDir()
			t.Setenv("TABLE_DATA", dir)
			srv, listener, err := start()
			if err != nil {
				t.Fatal(err)
			}
			h := srv.Handler.(*hub)
			t.Cleanup(func() {
				if err := srv.Close(); err != nil {
					t.Error(err)
				}
				if _, err := os.Stat(h.dir); !os.IsNotExist(err) {
					if err := cleanTable(srv); err != nil {
						t.Error(err)
					}
				}
			})
			advanceClock(h, 0)
			keys, seats := ratedTable(t, "http://"+listener.Addr().String()+apiPrefix)
			h.Lock()
			table := h.players[seats[0].token].table
			name, owner := table.names[0], table.owners[1]
			h.Unlock()
			defer func() {
				h.Lock()
				table.names[0], table.owners[1] = name, owner
				h.Unlock()
			}()
			for deal := 1; deal <= 6; deal++ {
				var response testReply
				playRatedDeal(t, seats, func(actor testSeat, rev int, body string) {
					// Cache the genuine pre-move view. The changed expectation
					// invalidates only the fresh projection after Rust commits.
					mobileState(t, actor)
					h.Lock()
					table.names[0] = "mismatched"
					h.Unlock()
					expectWarning("post-move view unavailable; retry scheduled")
					response = actor.post("act", body)
				})
				h.Lock()
				raw, _, err := h.call(table.rules.edition, map[string]any{"op": "table", "game": table.id, "seat": 0})
				if err == nil && raw.State != nil && !raw.State.Closed {
					table.names[0] = name
				}
				h.Unlock()
				if err != nil || raw.State == nil || raw.State.Game != nil {
					t.Fatal("Rust did not commit the deal")
				}
				if raw.State.Closed {
					if response.err != nil || response.status != 503 || response.body["error"] != "refresh_view" || response.body["ok"] != nil {
						t.Errorf("unconfirmed final move returned HTTP %d instead of refresh_view", response.status)
					}
					break
				}
				if deal == 6 {
					t.Fatal("rated pool did not close")
				}
				checkMutation(t, seats[0].post("next", fmt.Sprintf(`{"rev":%d}`, raw.Rev)), int(raw.Rev)+1)
			}
			// There are no more client requests. The only copy of the
			// confirmed game at this point is the Rust session database.
			if mode == "shutdown" {
				if err := srv.Close(); err != nil {
					t.Fatal(err)
				}
				if err := cleanTable(srv); err == nil {
					t.Fatal("shutdown discarded an unresolved result")
				}
				if _, err := os.Stat(filepath.Join(h.dir, "preferans.sqlite")); err != nil {
					t.Fatal("shutdown removed the only confirmed result")
				}
				h.Lock()
				table.names[0] = name
				h.Unlock()
				if err := cleanTable(srv); err != nil {
					t.Fatal(err)
				}
			} else {
				advanceClock(h, roomIdleLimit)
				expectWarning("post-move result still unavailable")
				h.Lock()
				h.expireIdle()
				kept := h.rooms[table.code] == table && h.active(owner) && len(h.players) == 0
				// Next, let projection validation pass but make settlement
				// fail before a pending result can be constructed.
				table.names[0], table.owners[1] = name, "missing"
				h.Unlock()
				if !kept {
					t.Fatal("expiry lost the unresolved result or kept seat credentials")
				}
				advanceClock(h, time.Minute)
				expectWarning("post-move result still unavailable")
				h.Lock()
				h.expireIdle()
				retrying := !table.recheckAt.IsZero() && len(h.book.pending) == 0 && h.rooms[table.code] == table
				table.owners[1] = owner
				h.Unlock()
				if !retrying {
					t.Fatal("settlement validation failure canceled recovery")
				}
				advanceClock(h, time.Minute)
				h.Lock()
				h.expireIdle()
				finished := len(h.rooms) == 0 && !h.active(owner)
				h.Unlock()
				if !finished {
					t.Fatal("recovered room retained a reservation")
				}
			}
			disk, err := loadProfiles(dir)
			if err != nil {
				t.Fatal(err)
			}
			for _, k := range keys {
				if disk.entries[digest(k)].Played != 1 {
					t.Fatal("missing or duplicate game after projection recovery")
				}
			}
		})
	}
}
