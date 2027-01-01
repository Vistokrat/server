package main

import (
	"crypto/rand"
	"encoding/json"
	shuffle "math/rand/v2"
	"net/http"
	"slices"
	"strings"
)

// Names are cosmetic. Seat ownership is always determined by the server.
// Keep the allow-list in sync with the localized labels in mobile/lib/bot_names.dart.
var botNames = [...]string{
	"Анна", "Лев", "Нина", "Миша", "Вера", "Иван", "Лиза", "Илья",
	"Оля", "Павел", "Соня", "Артём", "Лена", "Дима", "Маша", "Роман",
}

// Each existing seat reserves at most one name. There are at most six seats.
// Running out signals a bad catalogue. Never generate a nickname from user input.
func (t *room) nameBots(from, until int) bool {
	if from == until {
		return true
	}
	taken := make(map[string]bool)
	for _, name := range t.names {
		taken[strings.ToLower(strings.TrimPrefix(name, "Бот · "))] = true
	}
	for _, i := range shuffle.Perm(len(botNames)) {
		name := botNames[i]
		key := strings.ToLower(name)
		if taken[key] {
			continue
		}
		t.names[from] = "Бот · " + name
		taken[key] = true
		from++
		if from == until {
			return true
		}
	}
	return false
}

func (p player) mayFill() bool {
	return p.seat == 0 && !p.table.random && p.admission.owner != "" && p.table.owners[0] == p.admission.owner
}

// The hub lock serializes fill, joins and cancellation. The expected count
// binds a host tap to the lobby they actually saw. Never replace a late guest.
func (h *hub) fill(w http.ResponseWriter, p player, expected int) {
	t := p.table
	switch {
	case !p.mayFill():
		reject(w, 403, "cannot_fill")
		return
	case t.members >= t.humans():
		reject(w, 409, "full")
		return
	case expected != t.members:
		reject(w, 409, "lobby_changed")
		return
	}
	// Stage a new engine event. Even if a timed-out start committed in Rust,
	// no subsequent guest or retry can inherit its hand or score.
	next := *t
	next.id, next.startEvent = rand.Text(), rand.Text()
	next.names = slices.Clone(t.names)
	next.cache = make(map[int]snapshot)
	next.invites = nil
	next.levels = make([]int, 0, t.seats-t.members)
	for seat := t.members; seat < t.humans(); seat++ {
		owner := t.owners[(seat-t.members)%t.members]
		person := h.book.entries[owner]
		next.levels = append(next.levels, suggestedBot(person.Practice, person.BotPlayed))
	}
	next.levels = append(next.levels, t.levels...)
	if !next.nameBots(t.members, t.humans()) || h.startGame(&next) != nil {
		reject(w, 503, "engine_unavailable")
		return
	}
	next.members = next.seats
	next.activeAt = h.now()
	*t = next
	json.NewEncoder(w).Encode(map[string]bool{"ok": true})
}
