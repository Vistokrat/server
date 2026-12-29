package main

import (
	"crypto/rand"
	"encoding/json"
	"net/http"
	"slices"
	"time"
)

const (
	votingPeriod = 30 * time.Second
	pausePeriod  = 90 * time.Second
)

// The hub lock protects both the engine revision and this separate timeline.
// A rejected vote must not alter a single byte of the Rust game journal.
type council struct {
	generation  int64
	pending     *motion
	pausedUntil time.Time
	used        [6]bool
	declines    [6]struct {
		rev   int64
		retry bool
		until time.Time
	}
}

type motion struct {
	id, kind string
	author   int
	rev      int64
	expires  time.Time
	choices  [6]string
	yes, no  int
	tricks   []int
}

type proposal struct {
	Rev        int64
	Generation *int64
	Kind       string
	Tricks     []json.RawMessage
}

type ballot struct {
	Rev int64
	ID  string
	Yes *bool
}

// Allow an immediate correction. A second failed proposal at the same
// position must leave the table free to play before this seat may retry.
func (t *room) declined(v *motion, now time.Time) {
	d := &t.declines[v.author]
	if d.rev == v.rev && d.retry {
		d.until = now.Add(votingPeriod)
		d.retry = false
	} else {
		d.rev, d.retry, d.until = v.rev, true, time.Time{}
	}
}

func (t *room) expireControls(now time.Time) {
	if t.pending != nil && !now.Before(t.pending.expires) {
		t.declined(t.pending, t.pending.expires)
		t.pending = nil
		t.generation++
	}
	if !t.pausedUntil.IsZero() && !now.Before(t.pausedUntil) {
		t.pausedUntil = time.Time{}
		t.generation++
	}
}

func (t *room) blocked(w http.ResponseWriter) bool {
	switch {
	case !t.pausedUntil.IsZero():
		reject(w, 409, "paused")
	case t.pending != nil:
		reject(w, 409, "voting")
	default:
		return false
	}
	return true
}

func left(deadline, now time.Time) int64 {
	if !deadline.After(now) {
		return 0
	}
	return int64((deadline.Sub(now)-1)/time.Millisecond) + 1
}

func (h *hub) writeView(w http.ResponseWriter, p player, current snapshot, now time.Time) {
	// Never put a countdown or an individual ballot into another seat's cache.
	t := p.table
	control := map[string]any{
		"generation": t.generation, "used": t.used[p.seat],
		"pausedMs": left(t.pausedUntil, now), "vote": nil,
	}
	if v := t.pending; v != nil {
		required := t.humans()
		if v.kind == "pause" {
			required = t.humans()/2 + 1
		}
		vote := map[string]any{
			"id": v.id, "kind": v.kind, "by": v.author,
			"yes": v.yes, "no": v.no, "needed": required, "mine": v.choices[p.seat],
			"leftMs": left(v.expires, now),
		}
		if v.kind == "round" {
			vote["tricks"] = v.tricks
		}
		control["vote"] = vote
	}
	var reply map[string]json.RawMessage
	if json.Unmarshal(current.data, &reply) != nil || reply == nil {
		reject(w, 503, "view_unavailable")
		return
	}
	raw, err := json.Marshal(control)
	if err != nil {
		reject(w, 503, "view_unavailable")
		return
	}
	reply["control"] = raw
	if t.owners[0] != "" {
		players, err := json.Marshal(h.publicPlayers(t, t.seats))
		if err != nil {
			reject(w, 503, "view_unavailable")
			return
		}
		levels, err := json.Marshal(append([]int{}, t.levels...))
		if err != nil {
			reject(w, 503, "view_unavailable")
			return
		}
		reply["players"] = players
		reply["levels"] = levels
		reply["rated"] = json.RawMessage("false")
		if t.random && len(t.levels) == 0 {
			reply["rated"] = json.RawMessage("true")
		}
	}
	json.NewEncoder(w).Encode(reply)
}

func splitTricks(p player, view wireReply, rows []json.RawMessage) ([]int, bool) {
	g := view.State.Game
	n := p.table.seats
	if g == nil || g.Phase != "play" || g.Actor != p.seat || len(rows) != n || len(g.Tricks) != n {
		return nil, false
	}
	allowed := false
	for _, a := range g.Actions {
		if a.ID == "claim" {
			allowed = true
			break
		}
	}
	if !allowed {
		return nil, false
	}
	totals := make([]int, n)
	sum := 0
	for i, raw := range rows {
		var count *int
		if json.Unmarshal(raw, &count) != nil || count == nil || *count < g.Tricks[i] || *count > 10 ||
			(*count != g.Tricks[i] && !slices.Contains(view.State.Active, i)) {
			return nil, false
		}
		totals[i] = *count
		sum += *count
	}
	return totals, sum == 10
}

func (h *hub) propose(w http.ResponseWriter, p player, view wireReply, req proposal, now time.Time) {
	t := p.table
	if t.blocked(w) {
		return
	}
	if view.State.Closed || req.Rev != view.Rev || req.Generation == nil || *req.Generation != t.generation {
		reject(w, 409, "stale_revision")
		return
	}
	if d := t.declines[p.seat]; d.rev == view.Rev && now.Before(d.until) {
		reject(w, 409, "vote_cooldown")
		return
	}
	v := &motion{id: rand.Text(), kind: req.Kind, author: p.seat, rev: view.Rev, expires: now.Add(votingPeriod), yes: 1}
	if req.Kind != "round" && req.Tricks != nil {
		reject(w, 422, "bad_vote")
		return
	}
	switch req.Kind {
	case "pause":
		if t.used[p.seat] {
			reject(w, 409, "pause_used")
			return
		}
	case "end":
		// Everyone, including waiting players, must approve this proposal.
	case "round":
		if t.random || len(t.levels) > 0 {
			reject(w, 422, "bad_split")
			return
		}
		var ok bool
		if v.tricks, ok = splitTricks(p, view, req.Tricks); !ok {
			reject(w, 422, "bad_split")
			return
		}
	default:
		reject(w, 422, "bad_vote")
		return
	}
	v.choices[p.seat] = "yes"
	t.generation++
	t.activeAt = now
	if t.humans() == 1 {
		if v.kind == "pause" {
			t.used[p.seat] = true
			t.pausedUntil = now.Add(pausePeriod)
		} else {
			h.commit(w, p, view, map[string]any{"op": "online_end", "game": t.id, "rev": v.rev})
			return
		}
	} else {
		t.pending = v
	}
	json.NewEncoder(w).Encode(map[string]any{"ok": true, "rev": view.Rev})
}

func (h *hub) cast(w http.ResponseWriter, p player, view wireReply, req ballot, now time.Time) {
	t, v := p.table, p.table.pending
	if v == nil || view.State.Closed || v.id != req.ID || v.rev != view.Rev || req.Rev != v.rev || req.Yes == nil {
		reject(w, 409, "vote_expired")
		return
	}
	if v.choices[p.seat] != "" {
		reject(w, 409, "already_voted")
		return
	}
	t.activeAt = now
	if *req.Yes {
		v.choices[p.seat] = "yes"
		v.yes++
	} else {
		v.choices[p.seat] = "no"
		v.no++
	}
	approved, impossible := v.yes == t.humans(), v.no > 0
	if v.kind == "pause" {
		approved = pauseMajority(int32(v.yes), int32(t.humans())) == 1
		impossible = pauseMajority(int32(t.humans()-v.no), int32(t.humans())) == 0
	}
	if approved || impossible {
		t.pending = nil
		t.generation++
	}
	if impossible {
		t.declined(v, now)
	}
	if approved {
		if v.kind == "pause" {
			t.used[v.author] = true
			t.pausedUntil = now.Add(pausePeriod)
		} else {
			cmd := map[string]any{"op": "online_end", "game": t.id, "rev": v.rev}
			if v.kind == "round" {
				cmd["op"] = "online_round"
				cmd["seat"] = v.author
				cmd["tricks"] = v.tricks
			}
			h.commit(w, p, view, cmd)
			return
		}
	}
	json.NewEncoder(w).Encode(map[string]any{"ok": true, "rev": view.Rev})
}
