package main

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"
)

const inviteTTL = 15 * time.Minute

var validInvite = regexp.MustCompile(`^[a-zA-Z0-9_-]{20,128}$`)

type newTable struct {
	Seats      int
	Target     json.RawMessage
	Request    requestID
	ProfileKey string
	Bots       []int
}

type guest struct {
	Room       string
	Invite     string
	Request    requestID
	ProfileKey string
}

func (t *room) humans() int { return t.seats - len(t.levels) }

func (t *room) setName(seat int, p profile) {
	// Bots and anonymous placeholders have reserved display names. An ID,
	// never the spelling of a name, determines who may use this seat.
	name := p.Nick
	for i, other := range t.names {
		if i != seat && strings.EqualFold(name, other) {
			name = fmt.Sprintf("%s #%d", name, seat+1)
			break
		}
	}
	t.names[seat] = name
}

func (h *hub) newTable(w http.ResponseWriter, seats, goal int, levels []int) *room {
	if len(h.rooms) >= 16 {
		reject(w, 409, "room_limit")
		return nil
	}
	pin, err := h.pinRules(goal)
	if err != nil {
		reject(w, 503, "engine_unavailable")
		return nil
	}
	code, err := h.invitation()
	if err != nil {
		reject(w, 503, "room_unavailable")
		return nil
	}
	t := &room{id: rand.Text(), startEvent: rand.Text(), code: code, seats: seats, target: goal,
		rules: pin, names: make([]string, seats), cache: make(map[int]snapshot), levels: levels}
	for i := range t.humans() {
		t.names[i] = fmt.Sprintf("Игрок %d", i+1)
	}
	if !t.nameBots(t.humans(), t.seats) {
		reject(w, 503, "room_unavailable")
		return nil
	}
	return t
}

func (h *hub) freeForAdmission(w http.ResponseWriter, owner string) bool {
	if h.active(owner) {
		reject(w, 409, "active_room")
		return false
	}
	if _, queued := h.search[owner]; queued {
		reject(w, 409, "queued")
		return false
	}
	return true
}

func (h *hub) resume(w http.ResponseWriter, key string, v clientVersion) {
	owner, ok := h.identify(w, key, false)
	if !ok {
		return
	}
	for credential, p := range h.players {
		if p.admission.owner == owner && !p.table.closed {
			if v.accept(w, p.table.rules.edition) {
				h.acknowledge(w, p, credential)
			}
			return
		}
	}
	if v.accept(w, h.newRoomRules) {
		json.NewEncoder(w).Encode(map[string]bool{"active": false})
	}
}

func (h *hub) create(w http.ResponseWriter, req newTable, v clientVersion) {
	if req.Seats < 2 || req.Seats > 6 {
		reject(w, 400, "bad_capacity")
		return
	}
	goal := 20
	if req.Target != nil {
		if json.Unmarshal(req.Target, &goal) != nil || goal < 1 || goal > 100 {
			reject(w, 400, "bad_target")
			return
		}
	}
	owner, ok := h.identify(w, req.ProfileKey, len(req.Bots) == 0)
	if !ok {
		return
	}
	if len(req.Bots) >= req.Seats {
		reject(w, 400, "bad_bots")
		return
	}
	a := admission{id: req.Request, seats: req.Seats, target: string(req.Target), owner: owner, bots: fmt.Sprint(req.Bots)}
	if h.retryAdmission(w, a, v) || !v.accept(w, h.newRoomRules) || !h.freeForAdmission(w, owner) {
		return
	}
	levels := slices.Clone(req.Bots)
	for i, level := range levels {
		if level < -1 || level > 3 {
			reject(w, 400, "bad_bots")
			return
		}
		if level == -1 {
			person := h.book.entries[owner]
			levels[i] = suggestedBot(person.Practice, person.BotPlayed)
		}
	}
	t := h.newTable(w, req.Seats, goal, levels)
	if t != nil && h.takeSeat(w, t, a) {
		h.rooms[t.code] = t
	}
}

func (h *hub) join(w http.ResponseWriter, req guest, v clientVersion) {
	if (req.Room == "") == (req.Invite == "") {
		reject(w, 400, "invalid_json")
		return
	}
	owner, ok := h.identify(w, req.ProfileKey, req.Invite == "")
	if !ok {
		return
	}
	a := admission{id: req.Request, room: req.Room, owner: owner}
	if req.Invite != "" {
		if !validInvite.MatchString(req.Invite) {
			reject(w, 400, "expired_invite")
			return
		}
		a.invite = digest(req.Invite)
	}
	if h.retryAdmission(w, a, v) {
		return
	}
	t := h.rooms[req.Room]
	if req.Invite != "" {
		for _, candidate := range h.rooms {
			if expiry, issued := candidate.invites[a.invite]; issued && h.now().Before(expiry) {
				t = candidate
				break
			}
		}
		if t == nil {
			reject(w, 404, "expired_invite")
			return
		}
	}
	if t == nil || t.random {
		reject(w, 404, "unknown_room")
		return
	}
	if t.owners[0] != "" && owner == "" {
		reject(w, 401, "profile_missing")
		return
	}
	if !v.accept(w, t.rules.edition) || !h.freeForAdmission(w, owner) {
		return
	}
	if h.takeSeat(w, t, a) {
		delete(t.invites, a.invite)
		if t.members == t.seats {
			clear(t.invites)
		}
	}
}

func (h *hub) takeSeat(w http.ResponseWriter, t *room, a admission) bool {
	if t.members >= t.humans() {
		reject(w, 409, "full")
		return false
	}
	seat := t.members
	oldName := t.names[seat]
	t.owners[seat] = a.owner
	if a.owner != "" {
		t.setName(seat, h.book.entries[a.owner])
	}
	if seat+1 == t.humans() {
		if err := h.startGame(t); err != nil {
			t.names[seat] = oldName
			t.owners[seat] = ""
			// A failed projection may hide a committed start. Never bind a
			// different guest to that event, even when their nicks coincide.
			t.id, t.startEvent = rand.Text(), rand.Text()
			clear(t.cache)
			reject(w, 503, "engine_unavailable")
			return false
		}
	}
	key := rand.Text()
	p := player{table: t, seat: seat, admission: a}
	h.players[key] = p
	t.activeAt = h.now()
	t.members++
	if t.members == t.humans() {
		t.members = t.seats
	}
	h.acknowledge(w, p, key)
	return true
}

func (h *hub) invitationAction(w http.ResponseWriter, p player, revoke bool) {
	t := p.table
	if p.seat != 0 || t.random || p.admission.owner == "" {
		reject(w, 403, "cannot_invite")
		return
	}
	if t.members == t.seats {
		reject(w, 409, "full")
		return
	}
	now := h.now()
	if revoke {
		t.activeAt = now
		clear(t.invites)
		json.NewEncoder(w).Encode(map[string]bool{"ok": true})
		return
	}
	for key, expiry := range t.invites {
		if !now.Before(expiry) {
			delete(t.invites, key)
		}
	}
	if len(t.invites) >= t.humans()-t.members {
		reject(w, 409, "invite_limit")
		return
	}
	if t.invites == nil {
		t.invites = make(map[string]time.Time)
	}
	code := rand.Text()
	t.activeAt = now
	t.invites[digest(code)] = now.Add(inviteTTL)
	json.NewEncoder(w).Encode(map[string]string{"invite": code})
}

// Reject ambiguous duplicate keys and null scalar values before Go's typed
// JSON decoder can collapse them to their zero values. All routes have a
// flat object containing scalars or a single array of scalar values.
func validFields(raw []byte) bool {
	d := json.NewDecoder(strings.NewReader(string(raw)))
	if first, err := d.Token(); err != nil || first != json.Delim('{') {
		return false
	}
	keys := map[string]bool{}
	for d.More() {
		key, err := d.Token()
		name, ok := key.(string)
		if err != nil || !ok {
			return false
		}
		name = strings.ToLower(name)
		if keys[name] {
			return false
		}
		keys[name] = true
		val, err := d.Token()
		if err != nil || (val == nil && name != "tricks") {
			return false
		}
		if val == json.Delim('[') {
			for d.More() {
				element, err := d.Token()
				if err != nil || (element == nil && name != "tricks") {
					return false
				}
				if _, nested := element.(json.Delim); nested {
					return false
				}
			}
			if last, err := d.Token(); err != nil || last != json.Delim(']') {
				return false
			}
		} else if _, nested := val.(json.Delim); nested {
			return false
		}
	}
	last, err := d.Token()
	return err == nil && last == json.Delim('}')
}
