package main

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func checkAliases(t *testing.T, data map[string]any, humans int) {
	t.Helper()
	names := data["names"].([]any)
	if len(names) != 6 || data["humans"] != float64(humans) || data["members"] != 6.0 {
		t.Fatal("not a full six-seat game")
	}
	bots, ok := data["botNames"].([]any)
	if !ok {
		t.Fatal("bot names missing from lobby")
	}
	if len(bots) != 6-humans || !reflect.DeepEqual(bots, names[humans:]) {
		t.Fatal("bot list differs from seats")
	}
	used := map[string]bool{}
	for _, raw := range bots {
		name := raw.(string)
		label, ok := strings.CutPrefix(name, "Бот · ")
		if !ok || used[label] || !slices.Contains(strings.Fields("Анна Лев Нина Миша Вера Иван Лиза Илья Оля Павел Соня Артём Лена Дима Маша Роман"), label) {
			t.Fatal("not a unique, approved bot name")
		}
		used[label] = true
	}
}

func TestSixSeatCancelBeforeFillCannotRejoinByRetry(t *testing.T) {
	u, h := testServerHub(t)
	advanceClock(h, 0)
	a, b := makeSocialPlayer(t, u, "Lena"), makeSocialPlayer(t, u, "Dima")
	for _, p := range []socialTestPlayer{a, b} {
		if p.post("match", searchForm(p.key, 6, true)).expect(t, true)["waiting"] != true {
			t.Fatal("filled before consent deadline")
		}
	}
	advanceClock(h, 15*time.Second-time.Millisecond)
	b.post("cancel", cancelForm(b.key)).expect(t, true)
	advanceClock(h, time.Millisecond)
	a.token = a.post("match", searchForm(a.key, 6, true)).expect(t, true)["token"].(string)
	checkAliases(t, a.post("lobby", "{}").expect(t, true), 1)
	refusedVote(t, b.post("match", searchForm(b.key, 6, true)), "cancelled")
	if r := b.social("resume", map[string]any{}).expect(t, true); !reflect.DeepEqual(r, map[string]any{"active": false}) {
		t.Fatal("cancelled player allocated a seat")
	}
}

func TestSixSeatAutomaticFillWaitsForConsent(t *testing.T) {
	for _, humans := range []int{1, 2, 5} {
		t.Run(fmt.Sprint(humans), func(t *testing.T) {
			u, h := testServerHub(t)
			advanceClock(h, 0)
			group := make([]string, humans)
			a := testClient(t, u)
			for i := range group {
				key := deviceKey()
				group[i] = key
				registerAt(t, a, key, fmt.Sprintf("Test%d", i))
				if a.post("match", searchForm(key, 6, true)).expect(t, true)["waiting"] != true {
					t.Fatal("filled before delay")
				}
			}
			other := deviceKey()
			if humans < 5 {
				registerAt(t, a, other, "NoFill")
				a.post("match", searchForm(other, 6, false)).expect(t, true)
			}
			advanceClock(h, 15*time.Second-time.Millisecond)
			if a.post("match", searchForm(group[0], 6, true)).expect(t, true)["waiting"] != true {
				t.Fatal("filled early")
			}
			advanceClock(h, time.Millisecond)
			var first map[string]any
			for _, key := range group {
				c := testClient(t, u)
				adm := c.post("match", searchForm(key, 6, true)).expect(t, true)
				c.token = adm["token"].(string)
				l := c.post("lobby", "{}").expect(t, true)
				checkAliases(t, l, humans)
				if first == nil {
					first = l
				} else if l["room"] != first["room"] || !reflect.DeepEqual(l["names"], first["names"]) {
					t.Fatal("different seats after poll")
				}
				refusedVote(t, c.post("fill", `{"members":1}`), "cannot_fill")
				v := c.post("view", "{}").expect(t, true)
				if v["rated"] != false || !reflect.DeepEqual(v["state"].(map[string]any)["names"], l["names"]) {
					t.Fatal("invalid game names or rating")
				}
			}
			if humans < 5 && a.post("match", searchForm(other, 6, false)).expect(t, true)["waiting"] != true {
				t.Fatal("nonconsenting human was taken")
			}
		})
	}
}

func TestPrivateFillPreservesSeatsInvitesAndLevels(t *testing.T) {
	u, h := testServerHub(t)
	a, b, c := testClient(t, u), testClient(t, u), testClient(t, u)
	ka, kb, kc := deviceKey(), deviceKey(), deviceKey()
	registerAt(t, a, ka, "Alpha")
	registerAt(t, b, kb, "Bravo")
	registerAt(t, c, kc, "Charlie")
	adm := a.post("create", fmt.Sprintf(`{"seats":6,"profileKey":%q,"bots":[2,3]}`, ka)).expect(t, true)
	a.token = adm["token"].(string)
	previous := a.post("lobby", "{}").expect(t, true)
	if previous["canFill"] != true || previous["members"] != 1.0 {
		t.Fatal("host cannot complete the table")
	}
	inv := a.post("invite", "{}").expect(t, true)["invite"]
	b.token = b.post("join", fmt.Sprintf(`{"room":%q,"profileKey":%q}`, adm["room"], kb)).expect(t, true)["token"].(string)
	refusedVote(t, a.post("fill", `{"members":1}`), "lobby_changed")
	refusedVote(t, b.post("fill", `{"members":2}`), "cannot_fill")
	for _, bad := range []string{"{}", `{"members":0}`, `{"members":2,"members":1}`, `{"members":2,"owner":true}`} {
		a.post("fill", bad).expect(t, false)
	}
	before := a.post("lobby", "{}").expect(t, true)
	h.Lock()
	engine := h.engine
	h.engine = ""
	h.Unlock()
	if failed := a.post("fill", `{"members":2}`); failed.status != 503 || failed.body["error"] != "engine_unavailable" {
		t.Fatal("expected unavailable")
	}
	h.Lock()
	h.engine = engine
	h.Unlock()
	if !reflect.DeepEqual(before, a.post("lobby", "{}").expect(t, true)) {
		t.Fatal("failed start changed seats")
	}
	if a.post("fill", `{"members":2}`).expect(t, true)["ok"] != true {
		t.Fatal("fill not acknowledged")
	}
	after := a.post("lobby", "{}").expect(t, true)
	checkAliases(t, after, 2)
	if !reflect.DeepEqual(after["levels"], []any{0.0, 0.0, 2.0, 3.0}) || !reflect.DeepEqual(previous["botNames"], after["names"].([]any)[4:]) {
		t.Fatal("configured bots were replaced")
	}
	refusedVote(t, a.post("fill", `{"members":2}`), "full")
	refusedVote(t, c.post("join", fmt.Sprintf(`{"invite":%q,"profileKey":%q}`, inv, kc)), "expired_invite")
	resume := c.post("resume", fmt.Sprintf(`{"profileKey":%q}`, kb)).expect(t, true)
	if resume["token"] != b.token || resume["seat"] != 1.0 {
		t.Fatal("lost human seat")
	}
	for _, p := range []testSeat{a, b} {
		v := p.post("view", "{}").expect(t, true)
		if !reflect.DeepEqual(v["state"].(map[string]any)["names"], after["names"]) || v["rev"] != 1.0 {
			t.Fatal("room changed after repeated start or reconnect")
		}
	}
}

func TestFillAndJoinCannotClaimSameSeat(t *testing.T) {
	u := testServer(t)
	a, b := testClient(t, u), testClient(t, u)
	ka, kb := deviceKey(), deviceKey()
	registerAt(t, a, ka, "North")
	registerAt(t, b, kb, "South")
	adm := a.post("create", fmt.Sprintf(`{"seats":6,"profileKey":%q}`, ka)).expect(t, true)
	a.token = adm["token"].(string)
	ch := make(chan testReply, 1)
	go func() { ch <- b.post("join", fmt.Sprintf(`{"room":%q,"profileKey":%q}`, adm["room"], kb)) }()
	f := a.post("fill", `{"members":1}`)
	j := <-ch
	if j.status == 200 {
		j.expect(t, true)
		refusedVote(t, f, "lobby_changed")
		a.post("fill", `{"members":2}`).expect(t, true)
		checkAliases(t, a.post("lobby", "{}").expect(t, true), 2)
	} else {
		refusedVote(t, j, "full")
		f.expect(t, true)
		checkAliases(t, a.post("lobby", "{}").expect(t, true), 1)
	}
}
