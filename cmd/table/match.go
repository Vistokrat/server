package main

import (
	"crypto/rand"
	"encoding/json"
	"net/http"
	"slices"
	"sort"
	"time"
)

// A poll is an idempotent write. Once seats are assigned the same attempt
// always resolves to the same seat, including a cancel racing the final join.
type matchRequest struct {
	ProfileKey string
	Seats      int
	Bots       *bool
	Request    requestID
}

type cancelRequest struct {
	ProfileKey string
	Request    requestID
}

type waitingPlayer struct {
	form        admission
	rating      int
	first, last time.Time
}

const queueTTL = 45 * time.Second
const fillDelay = 15 * time.Second

func (h *hub) pruneQueue(now time.Time) {
	for owner, q := range h.search {
		if now.Sub(q.last) >= queueTTL {
			delete(h.search, owner)
		}
	}
	for id, until := range h.cancelled {
		if !now.Before(until) {
			delete(h.cancelled, id)
		}
	}
}

func (h *hub) cancel(w http.ResponseWriter, req cancelRequest, v clientVersion) {
	owner, ok := h.identify(w, req.ProfileKey, false)
	if !ok {
		return
	}
	if req.Request == "" {
		reject(w, 400, "invalid_json")
		return
	}
	for key, p := range h.players {
		if p.admission.id != req.Request {
			continue
		}
		if p.admission.owner != owner || !p.table.random {
			reject(w, 409, "request_conflict")
			return
		}
		if v.accept(w, p.table.rules.edition) {
			h.acknowledge(w, p, key)
		}
		return
	}
	if !v.accept(w, h.newRoomRules) {
		return
	}
	stamp := owner + string(req.Request)
	if _, exists := h.cancelled[stamp]; exists {
		json.NewEncoder(w).Encode(map[string]bool{"ok": true})
		return
	}
	if len(h.cancelled) >= 2048 {
		reject(w, 503, "unavailable")
		return
	}
	if q, ok := h.search[owner]; ok {
		if q.form.id != req.Request {
			reject(w, 409, "request_conflict")
			return
		}
		delete(h.search, owner)
	}
	// A racing cancel can arrive before the first poll. Keep a bounded
	// tombstone so delayed polls cannot unexpectedly enrol the device again.
	h.cancelled[stamp] = h.now().Add(2 * time.Minute)
	json.NewEncoder(w).Encode(map[string]bool{"ok": true})
}

func (h *hub) match(w http.ResponseWriter, req matchRequest, v clientVersion) {
	owner, ok := h.identify(w, req.ProfileKey, false)
	if !ok {
		return
	}
	if req.Seats < 2 || req.Seats > 6 {
		reject(w, 400, "bad_capacity")
		return
	}
	if req.Bots == nil || req.Request == "" {
		reject(w, 400, "invalid_json")
		return
	}
	a := admission{id: req.Request, owner: owner, seats: req.Seats, random: true, fill: *req.Bots}
	if h.retryAdmission(w, a, v) || !v.accept(w, h.newRoomRules) {
		return
	}
	if h.active(owner) {
		reject(w, 409, "active_room")
		return
	}
	if _, found := h.cancelled[owner+string(a.id)]; found {
		reject(w, 409, "cancelled")
		return
	}
	now := h.now()
	q, found := h.search[owner]
	if found && q.form != a {
		reject(w, 409, "queued")
		return
	}
	if !found {
		if len(h.search) >= 96 {
			reject(w, 409, "room_limit")
			return
		}
		for _, other := range h.search {
			if other.form.id == a.id {
				reject(w, 409, "request_conflict")
				return
			}
		}
		q = waitingPlayer{form: a, first: now, rating: h.book.entries[owner].Rating}
	}
	q.last = now
	h.search[owner] = q
	selected := h.candidates(q, now, false)
	if len(selected) < req.Seats {
		if !a.fill || now.Sub(q.first) < fillDelay {
			json.NewEncoder(w).Encode(map[string]bool{"waiting": true})
			return
		}
		// Every participant must have chosen bots and waited the full delay.
		selected = h.candidates(q, now, true)
	}
	levels := make([]int, 0, req.Seats-len(selected))
	for len(selected)+len(levels) < req.Seats {
		p := h.book.entries[selected[len(levels)%len(selected)].form.owner]
		levels = append(levels, suggestedBot(p.Practice, p.BotPlayed))
	}
	t := h.newTable(w, req.Seats, 10, levels)
	if t == nil {
		return
	}
	t.random = true
	for i, candidate := range selected {
		t.owners[i] = candidate.form.owner
		t.setName(i, h.book.entries[candidate.form.owner])
	}
	if err := h.startGame(t); err != nil {
		reject(w, 503, "engine_unavailable")
		return
	}
	t.members = t.seats
	h.rooms[t.code] = t
	var ownKey string
	for seat, candidate := range selected {
		key := rand.Text()
		h.players[key] = player{table: t, seat: seat, admission: candidate.form}
		delete(h.search, candidate.form.owner)
		if candidate.form.owner == owner {
			ownKey = key
		}
	}
	h.acknowledge(w, h.players[ownKey], ownKey)
}

func distance(a, b int) int { return max(a, b) - min(a, b) }

func compatiblePair(a, b waitingPlayer, now time.Time) bool {
	// Both players must have waited long enough to widen their own search.
	waited := min(now.Sub(a.first), now.Sub(b.first)) / time.Second
	seconds := int32(max(0, min(140, waited)))
	return searchCompatible(int32(distance(a.rating, b.rating)), seconds) == 1
}

func (h *hub) candidates(q waitingPlayer, now time.Time, fill bool) []waitingPlayer {
	list := make([]waitingPlayer, 0, len(h.search))
	for _, other := range h.search {
		if other.form.seats != q.form.seats || other.form.owner == q.form.owner {
			continue
		}
		if fill && (!other.form.fill || now.Sub(other.first) < fillDelay) {
			continue
		}
		if compatiblePair(q, other, now) {
			list = append(list, other)
		}
	}
	sort.Slice(list, func(i, j int) bool {
		a, b := distance(q.rating, list[i].rating), distance(q.rating, list[j].rating)
		if a == b {
			if list[i].first.Equal(list[j].first) {
				return list[i].form.owner < list[j].form.owner
			}
			return list[i].first.Before(list[j].first)
		}
		return a < b
	})
	// Preserve the nearest-first choice when it already fills the table.
	best := []waitingPlayer{q}
	for _, candidate := range list {
		if !slices.ContainsFunc(best, func(p waitingPlayer) bool {
			return !compatiblePair(candidate, p, now)
		}) {
			best = append(best, candidate)
			if len(best) == q.form.seats {
				return best
			}
		}
	}
	if len(best) == len(list)+1 {
		return best
	}
	// A nearest neighbour can exclude a whole compatible group. Try every
	// possible rating interval containing q. Anyone inside who accepts both
	// extremes accepts every other member, even with different wait times.
	bounds := append([]waitingPlayer{q}, list...)
	group := make([]waitingPlayer, 1, q.form.seats)
	group[0] = q
	for _, low := range bounds {
		if low.rating > q.rating {
			continue
		}
		for _, high := range bounds {
			if high.rating < q.rating || !compatiblePair(low, high, now) {
				continue
			}
			group = group[:1]
			for _, candidate := range list {
				if candidate.rating < low.rating || candidate.rating > high.rating ||
					!compatiblePair(low, candidate, now) || !compatiblePair(high, candidate, now) {
					continue
				}
				group = append(group, candidate)
				if len(group) == q.form.seats {
					return group
				}
			}
			if len(group) > len(best) {
				best = append(best[:0], group...)
			}
		}
	}
	return best
}
