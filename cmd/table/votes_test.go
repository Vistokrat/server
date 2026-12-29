package main

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func controlAt(t *testing.T, c testSeat) map[string]any {
	t.Helper()
	return c.post("view", "{}").expect(t, true)["control"].(map[string]any)
}

func proposeAt(t *testing.T, c testSeat, rev int, kind string, tricks ...int) string {
	t.Helper()
	gen := controlAt(t, c)["generation"]
	body, err := json.Marshal(map[string]any{"rev": rev, "generation": gen, "kind": kind, "tricks": tricks})
	if err != nil {
		t.Fatal(err)
	}
	checkMutation(t, c.post("propose", string(body)), rev)
	v := controlAt(t, c)["vote"].(map[string]any)
	if v["mine"] != "yes" || v["yes"] != 1.0 || v["no"] != 0.0 || v["kind"] != kind {
		t.Fatalf("wrong initial vote for %s", kind)
	}
	return v["id"].(string)
}

func castAt(c testSeat, rev int, id string, yes bool) testReply {
	return c.post("vote", fmt.Sprintf(`{"rev":%d,"id":%q,"yes":%t}`, rev, id, yes))
}

func refusedVote(t *testing.T, reply testReply, reason string) {
	t.Helper()
	if got := reply.expect(t, false)["error"]; got != reason {
		t.Fatalf("expected refusal %s, got %v", reason, got)
	}
}

func TestPauseDeadlineAndEachSeatQuota(t *testing.T) {
	url, h := testServerHub(t)
	advanceClock(h, 0)
	p, _ := testTable(t, url, 6)
	initial, original := p[0].view(t, 0, 1)
	actor := p[initial.Game.Actor]
	const pass = `{"rev":1,"id":"pass"}`
	id := proposeAt(t, p[5], 1, "pause")
	v := controlAt(t, actor)["vote"].(map[string]any)
	if v["needed"] != 4.0 || v["leftMs"] != 30000.0 || v["mine"] != "" {
		t.Fatal("wrong six-seat majority, time or personal vote")
	}
	refusedVote(t, castAt(p[5], 1, id, true), "already_voted")
	refusedVote(t, actor.post("act", pass), "voting")
	refusedVote(t, p[0].post("propose", `{"rev":1,"generation":1,"kind":"end"}`), "voting")
	for _, seat := range []int{0, 1} {
		checkMutation(t, castAt(p[seat], 1, id, true), 1)
	}
	advanceClock(h, 30*time.Second-time.Nanosecond)
	c := controlAt(t, p[3])
	v = c["vote"].(map[string]any)
	if v["yes"] != 3.0 || c["pausedMs"] != 0.0 || v["leftMs"] != 1.0 {
		t.Fatal("three votes must not pause a six-seat table")
	}
	advanceClock(h, time.Nanosecond)
	refusedVote(t, castAt(p[2], 1, id, true), "vote_expired")
	if c := controlAt(t, p[5]); c["vote"] != nil || c["used"] != false {
		t.Fatal("expired vote spent the allowance")
	}
	refusedVote(t, p[5].post("propose", `{"rev":1,"generation":0,"kind":"pause"}`), "stale_revision")
	retry := proposeAt(t, p[5], 1, "pause")
	refusedVote(t, castAt(p[2], 1, id, true), "vote_expired")
	for i := 0; i < 3; i++ {
		checkMutation(t, castAt(p[i], 1, retry, true), 1)
	}
	for i, player := range p {
		c := controlAt(t, player)
		if c["pausedMs"] != 90000.0 || c["vote"] != nil || c["used"] != (i == 5) {
			t.Fatalf("timing or quota mismatch at seat %d", i)
		}
	}
	advanceClock(h, 90*time.Second-time.Nanosecond)
	refusedVote(t, actor.post("act", pass), "paused")
	refusedVote(t, p[0].post("next", `{"rev":1}`), "paused")
	refusedVote(t, p[0].post("propose", `{"rev":1,"generation":4,"kind":"end"}`), "paused")
	advanceClock(h, time.Nanosecond)
	if c := controlAt(t, actor); c["pausedMs"] != 0.0 || c["vote"] != nil {
		t.Fatal("pause did not expire at 90 seconds")
	}
	refusedVote(t, actor.post("act", pass), "stale_revision")
	refusedVote(t, p[5].post("propose", `{"rev":1,"generation":5,"kind":"pause"}`), "pause_used")
	other := proposeAt(t, p[0], 1, "pause")
	for i := 1; i <= 3; i++ {
		checkMutation(t, castAt(p[i], 1, other, false), 1)
	}
	if c := controlAt(t, p[0]); c["vote"] != nil || c["used"] != false {
		t.Fatal("declined pause spent the other seat's allowance")
	}
	if _, after := p[0].view(t, 0, 1); after != original {
		t.Fatal("vote changed the underlying game")
	}
	checkMutation(t, actor.post("act", `{"rev":1,"generation":7,"id":"pass"}`), 2)
}

func TestLastBallotAndMoveCannotBothCommit(t *testing.T) {
	p, _ := testTable(t, testServer(t), 3)
	initial, _ := p[0].view(t, 0, 1)
	id := proposeAt(t, p[0], 1, "pause")
	start := make(chan struct{})
	vote, move := make(chan testReply, 1), make(chan testReply, 1)
	go func() { <-start; vote <- castAt(p[1], 1, id, true) }()
	go func() { <-start; move <- p[initial.Game.Actor].post("act", `{"rev":1,"generation":1,"id":"pass"}`) }()
	close(start)
	checkMutation(t, <-vote, 1)
	if reason := (<-move).expect(t, false)["error"]; reason != "voting" && reason != "paused" {
		t.Fatalf("unexpected concurrent rejection %v", reason)
	}
	if current, _ := p[0].view(t, 0, 1); !reflect.DeepEqual(initial, current) {
		t.Fatal("concurrent move changed paused game")
	}
}

func TestRejectedBallotsAllowPlay(t *testing.T) {
	url, h := testServerHub(t)
	advanceClock(h, 0)
	p, _ := testTable(t, url, 3)
	for range 2 {
		id := proposeAt(t, p[2], 1, "end")
		checkMutation(t, castAt(p[0], 1, id, false), 1)
	}
	refusedVote(t, p[2].post("propose", `{"rev":1,"generation":4,"kind":"pause"}`), "vote_cooldown")
	v, _ := p[0].view(t, 0, 1)
	checkMutation(t, p[v.Game.Actor].post("act", `{"rev":1,"generation":4,"id":"pass"}`), 2)
	advanceClock(h, time.Second)
	// Both the first attempt and its correction belong to the new position.
	for range 2 {
		id := proposeAt(t, p[2], 2, "end")
		checkMutation(t, castAt(p[0], 2, id, false), 2)
	}
	refusedVote(t, p[2].post("propose", `{"rev":2,"generation":8,"kind":"pause"}`), "vote_cooldown")
	advanceClock(h, votingPeriod)
	proposeAt(t, p[2], 2, "pause")
}

func TestGenerationCompatibility(t *testing.T) {
	url := testServer(t)
	for _, field := range []string{"", `,"generation":0`} {
		p, _ := testTable(t, url, 3)
		view, _ := p[0].view(t, 0, 1)
		actor := p[view.Game.Actor]
		for _, bad := range []string{`,"generation":null`, `,"generation":0,"Generation":null`} {
			refusedVote(t, actor.post("act", `{"rev":1,"id":"pass"`+bad+"}"), "invalid_json")
			refusedVote(t, actor.post("propose", `{"rev":1,"kind":"end"`+bad+"}"), "invalid_json")
		}
		control := controlAt(t, actor)
		if control["generation"] != 0.0 || control["vote"] != nil {
			t.Fatal("invalid generation changed the initial ballot")
		}
		refusedVote(t, actor.post("propose", `{"rev":1,"kind":"end"}`), "stale_revision")
		checkMutation(t, actor.post("propose", `{"rev":1,"kind":"end","generation":0}`), 1)
		id := controlAt(t, actor)["vote"].(map[string]any)["id"].(string)
		checkMutation(t, castAt(p[(view.Game.Actor+1)%3], 1, id, false), 1)
		refusedVote(t, actor.post("act", `{"rev":1,"id":"pass"`+field+"}"), "stale_revision")
		refusedVote(t, actor.post("propose", `{"rev":1,"kind":"end"`+field+"}"), "stale_revision")
		p[0].view(t, 0, 1)

		// Play another table to a real between-deals state at generation zero.
		p, _ = testTable(t, url, 3)
		for i, id := range []string{"bid:0", "pass", "pass", "take", "discard", "order:0", "pass", "pass"} {
			current, _ := p[0].view(t, 0, i+1)
			seat := current.Game.Actor
			if id == "discard" {
				own, _ := p[seat].view(t, seat, i+1)
				id = fmt.Sprintf("discard:%d:%d", own.Game.Hand[0], own.Game.Hand[11])
			}
			checkMutation(t, p[seat].post("act", fmt.Sprintf(`{"rev":%d,"id":%q%s}`, i+1, id, field)), i+2)
		}
		refusedVote(t, p[0].post("next", `{"rev":9,"generation":null}`), "invalid_json")
		p[0].view(t, 0, 9)
		checkMutation(t, p[0].post("next", `{"rev":9`+field+"}"), 10)
	}
}

func TestUnanimousRoundAndEnd(t *testing.T) {
	url, h := testServerHub(t)
	advanceClock(h, 0)
	p, _ := testTable(t, url, 6)
	// All pass, then resolve the two kitty indicators with legal cards.
	for rev := 1; rev <= 9; rev++ {
		view, _ := p[0].view(t, 0, rev)
		seat := view.Game.Actor
		id := "pass"
		if rev > 3 {
			own, _ := p[seat].view(t, seat, rev)
			for _, action := range own.Game.Actions {
				if strings.HasPrefix(action.ID, "card:") {
					id = action.ID
					break
				}
			}
		}
		checkMutation(t, p[seat].post("act", fmt.Sprintf(`{"rev":%d,"id":%q}`, rev, id)), rev+1)
	}
	board, _ := p[0].view(t, 0, 10)
	seat := board.Game.Actor
	_, original := p[seat].view(t, seat, 10)
	var state struct{ Game struct{ Tricks []int } }
	if err := json.Unmarshal([]byte(original), &state); err != nil {
		t.Fatal(err)
	}
	totals := state.Game.Tricks
	totals[board.Active[0]] += 8
	refusedVote(t, p[seat].post("act", `{"rev":10,"id":"claim"}`), "illegal_action")
	for _, bad := range []string{"[0,10,1,0,0,0]", "[0,0,0,0,0,10]", "[null,10,0,0,0,0]"} {
		refusedVote(t, p[seat].post("propose", fmt.Sprintf(`{"rev":10,"generation":0,"kind":"round","tricks":%s}`, bad)), "bad_split")
	}
	id := proposeAt(t, p[seat], 10, "round", totals...)
	checkMutation(t, castAt(p[(seat+1)%6], 10, id, false), 10)
	if _, after := p[seat].view(t, seat, 10); after != original {
		t.Fatal("refusal changed hand, turn or ledger")
	}
	id = proposeAt(t, p[seat], 10, "round", totals...)
	for i := 1; i < 5; i++ {
		checkMutation(t, castAt(p[(seat+i)%6], 10, id, true), 10)
	}
	if _, pending := p[seat].view(t, seat, 10); pending != original {
		t.Fatal("five of six players cannot settle a deal")
	}
	last := p[(seat+5)%6]
	checkMutation(t, castAt(last, 10, id, true), 11)
	refusedVote(t, castAt(last, 10, id, true), "vote_expired")
	result, _ := p[0].view(t, 0, 11)
	if result.Game != nil || result.Closed || slices.Max(result.Balances) <= 0 {
		t.Fatal("agreed round failed to settle")
	}
	ledger := p[0].post("view", "{}").expect(t, true)["state"].(map[string]any)["ledger"]
	refusedVote(t, p[0].post("next", `{"rev":11}`), "stale_revision")
	refusedVote(t, p[0].post("next", `{"rev":11,"generation":0}`), "stale_revision")
	checkMutation(t, p[0].post("next", `{"rev":11,"generation":4}`), 12)
	id = proposeAt(t, p[5], 12, "end")
	checkMutation(t, castAt(p[0], 12, id, false), 12)
	if current, _ := p[0].view(t, 0, 12); current.Closed || current.Game == nil {
		t.Fatal("end refusal did not resume the deal")
	}
	id = proposeAt(t, p[5], 12, "end")
	for i := 0; i < 4; i++ {
		checkMutation(t, castAt(p[i], 12, id, true), 12)
	}
	checkMutation(t, castAt(p[4], 12, id, true), 13)
	for i, client := range p {
		final, _ := client.view(t, i, 13)
		after := client.post("view", "{}").expect(t, true)["state"].(map[string]any)
		if !final.Closed || final.Game != nil || !slices.Equal(final.Balances, result.Balances) || !reflect.DeepEqual(ledger, after["ledger"]) {
			t.Fatalf("unfinished deal changed score at seat %d", i)
		}
	}
}
