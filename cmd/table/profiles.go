package main

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// Only this public projection is ever sent to other seats. The server stores
// a digest of a random device secret, separate from the public player ID.
type profile struct {
	ID           string `json:"id"`
	Nick         string `json:"nick"`
	Rating       int    `json:"rating"`
	Played       int    `json:"played"`
	Wins         int    `json:"wins"`
	Practice     int    `json:"practice"`
	BotPlayed    int    `json:"botPlayed"`
	BotWins      int    `json:"botWins"`
	Friendly     int    `json:"friendly"`
	FriendPlayed int    `json:"friendPlayed"`
	FriendWins   int    `json:"friendWins"`
}

type profileBook struct {
	file, journal string
	entries       map[string]profile
	pending       map[string]map[string]profileUpdate
	unlogged      bool
}

// One result owns its participants until the profile replacement and the
// journal cleanup have both succeeded. No device credentials are journaled.
type profileUpdate struct {
	Before profile `json:"before"`
	After  profile `json:"after"`
}

var devicePattern = regexp.MustCompile(`^[a-f0-9]{64}$`)
var nickPattern = regexp.MustCompile(`^[а-яА-ЯёЁa-zA-Z0-9._ -]{1,16}$`)
var nickSymbol = regexp.MustCompile(`[а-яА-ЯёЁa-zA-Z0-9]`)
var playerID = regexp.MustCompile(`^[A-Z2-7]{12}$`)

func validNick(s string) bool {
	return strings.TrimSpace(s) == s && nickPattern.MatchString(s) && nickSymbol.MatchString(s)
}

func digest(key string) string {
	value := sha256.Sum256([]byte(key))
	return hex.EncodeToString(value[:])
}

func (p profile) valid() bool {
	return playerID.MatchString(p.ID) && validNick(p.Nick) &&
		p.Rating >= 100 && p.Rating <= 3000 && p.Played >= p.Wins && p.Wins >= 0 &&
		p.Practice >= 100 && p.Practice <= 3000 && p.BotPlayed >= p.BotWins && p.BotWins >= 0 &&
		p.Friendly >= 100 && p.Friendly <= 3000 && p.FriendPlayed >= p.FriendWins && p.FriendWins >= 0
}

const profileLimit = 10000

func loadProfiles(dir string) (profileBook, error) {
	b := profileBook{entries: make(map[string]profile), pending: make(map[string]map[string]profileUpdate)}
	if dir == "" {
		return b, nil
	} // Isolated tests have no persistent directory.
	if !filepath.IsAbs(dir) {
		return b, errors.New("expected an absolute profile directory")
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return b, err
	}
	if info, err := os.Lstat(dir); err != nil || !info.IsDir() {
		return b, errors.New("unsafe profile directory")
	}
	b.file = filepath.Join(dir, "players-v1.json")
	b.journal = filepath.Join(dir, "pending-results-v1.json")
	if readProfileFile(b.file, &b.entries) != nil || b.entries == nil || len(b.entries) > profileLimit {
		return b, errors.New("invalid profile database")
	}
	seen := map[string]bool{}
	for key, p := range b.entries {
		if !devicePattern.MatchString(key) || !p.valid() || seen[p.ID] {
			return b, errors.New("invalid player record")
		}
		seen[p.ID] = true
	}
	if readProfileFile(b.journal, &b.pending) != nil || b.pending == nil {
		return b, errors.New("invalid result journal")
	}
	owners := map[string]bool{}
	for game, changes := range b.pending {
		if !validInvite.MatchString(game) || len(changes) == 0 || len(changes) > 6 {
			return b, errors.New("invalid pending game")
		}
		for owner, change := range changes {
			current, ok := b.entries[owner]
			if !ok || owners[owner] || !change.Before.valid() || !change.After.valid() ||
				change.Before.ID != change.After.ID || change.Before.Nick != change.After.Nick ||
				(current != change.Before && current != change.After) {
				return b, errors.New("conflicting pending profile")
			}
			owners[owner] = true
		}
	}
	return b, nil
}

func readProfileFile(path string, target any) error {
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil || !info.Mode().IsRegular() || info.Size() > 8<<20 {
		return errors.New("invalid profile file")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, target)
}

func writeProfileFile(path string, data any) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".players-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(data)
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

// The hub lock is held for an entire result. Persist every participant in
// one atomic replacement, then make the new totals visible to other callers.
func (b *profileBook) save(next map[string]profile) error {
	if b.file != "" {
		if err := writeProfileFile(b.file, next); err != nil {
			return err
		}
	}
	b.entries = next
	return nil
}

func (b *profileBook) recordPending() error {
	if b.journal == "" {
		b.unlogged = true
		return errors.New("missing result journal path")
	}
	err := writeProfileFile(b.journal, b.pending)
	b.unlogged = err != nil
	return err
}

// Use absolute after-images so a crash after the profile rename but before
// journal cleanup cannot add the same game twice. Preserve unrelated edits.
func (h *hub) retrySettlements() error {
	b := &h.book
	if len(b.pending) == 0 {
		return nil
	}
	next := maps.Clone(b.entries)
	for _, changes := range b.pending {
		for owner, change := range changes {
			next[owner] = change.After
		}
	}
	if err := b.save(next); err != nil {
		if b.unlogged {
			return errors.Join(err, b.recordPending())
		}
		return err
	}
	b.unlogged = false
	if err := os.Remove(b.journal); err != nil && !os.IsNotExist(err) {
		return err
	}
	for _, t := range h.rooms {
		if _, ok := b.pending[t.id]; ok {
			t.closed = true
		}
	}
	clear(b.pending)
	return nil
}

func (h *hub) active(owner string) bool {
	if owner == "" {
		return false
	}
	for _, changes := range h.book.pending {
		if _, ok := changes[owner]; ok {
			return true
		}
	}
	// Recovery can outlive expired seat credentials.
	for _, t := range h.rooms {
		if !t.closed && slices.Contains(t.owners[:t.humans()], owner) {
			return true
		}
	}
	return false
}

func (h *hub) identify(w http.ResponseWriter, raw string, optional bool) (string, bool) {
	if optional && raw == "" {
		return "", true
	}
	if !devicePattern.MatchString(raw) {
		reject(w, 400, "invalid_profile")
		return "", false
	}
	owner := digest(raw)
	if _, ok := h.book.entries[owner]; !ok {
		reject(w, 404, "profile_missing")
		return "", false
	}
	return owner, true
}

type profileRequest struct {
	ProfileKey string
	Nick       *string
}

func (h *hub) profile(w http.ResponseWriter, req profileRequest) {
	if !devicePattern.MatchString(req.ProfileKey) {
		reject(w, 400, "invalid_profile")
		return
	}
	key := digest(req.ProfileKey)
	current, exists := h.book.entries[key]
	if req.Nick == nil {
		if !exists {
			reject(w, 404, "profile_missing")
			return
		}
	} else if current.Nick != *req.Nick || !exists {
		if !validNick(*req.Nick) {
			reject(w, 400, "invalid_nick")
			return
		}
		if h.active(key) {
			reject(w, 409, "active_room")
			return
		}
		if _, ok := h.search[key]; ok {
			reject(w, 409, "queued")
			return
		}
		if !exists {
			if len(h.book.entries) >= profileLimit {
				reject(w, 503, "unavailable")
				return
			}
			ids := make(map[string]bool, len(h.book.entries))
			for _, p := range h.book.entries {
				ids[p.ID] = true
			}
			current = profile{Rating: 1200, Practice: 1200, Friendly: 1200}
			for {
				current.ID = strings.ToUpper(rand.Text()[:12])
				if !ids[current.ID] {
					break
				}
			}
		}
		current.Nick = *req.Nick
		next := maps.Clone(h.book.entries)
		next[key] = current
		if h.book.save(next) != nil {
			reject(w, 503, "unavailable")
			return
		}
	}
	json.NewEncoder(w).Encode(current)
}

func (h *hub) publicPlayers(t *room, n int) []*profile {
	list := make([]*profile, n)
	for i, owner := range t.owners[:n] {
		if record, ok := h.book.entries[owner]; ok {
			list[i] = &record
		}
	}
	return list
}

// Only the authoritative snapshot of a naturally completed game counts.
func (h *hub) settle(t *room, scores []int) error {
	if t.closed || t.early || t.owners[0] == "" {
		t.closed = true
		return nil
	}
	if _, ok := h.book.pending[t.id]; ok {
		if err := h.retrySettlements(); err != nil {
			return err
		}
		t.closed = true
		return nil
	}
	if len(scores) != t.seats {
		return errors.New("invalid balance count")
	}
	ratings := make([]int, t.seats)
	practice := len(t.levels) > 0
	for i := range ratings {
		if i >= t.humans() {
			ratings[i] = botSkill(t.levels[i-t.humans()])
			continue
		}
		person, ok := h.book.entries[t.owners[i]]
		if !ok {
			return errors.New("missing rated player")
		}
		switch {
		case practice:
			ratings[i] = person.Practice
		case t.random:
			ratings[i] = person.Rating
		default:
			ratings[i] = person.Friendly
		}
	}
	next := maps.Clone(h.book.entries)
	for i := 0; i < t.humans(); i++ {
		owner := t.owners[i]
		p := next[owner]
		opponents, results := make([]int, 0, t.seats-1), make([]int, 0, t.seats-1)
		win := true
		for j, s := range scores {
			if j == i {
				continue
			}
			if s >= scores[i] {
				win = false
			}
			opponents = append(opponents, ratings[j])
			results = append(results, s)
		}
		value := max(100, min(3000, ratings[i]+ratingChange(ratings[i], opponents, scores[i], results)))
		switch {
		case practice:
			p.Practice = value
			p.BotPlayed++
			if win {
				p.BotWins++
			}
		case t.random:
			p.Rating = value
			p.Played++
			if win {
				p.Wins++
			}
		default:
			p.Friendly = value
			p.FriendPlayed++
			if win {
				p.FriendWins++
			}
		}
		if !p.valid() {
			return errors.New("invalid calculated statistics")
		}
		next[owner] = p
	}
	if err := h.book.save(next); err != nil {
		changes := make(map[string]profileUpdate, t.humans())
		for _, owner := range t.owners[:t.humans()] {
			changes[owner] = profileUpdate{Before: h.book.entries[owner], After: next[owner]}
		}
		h.book.pending[t.id] = changes
		return errors.Join(err, h.book.recordPending())
	}
	t.closed = true
	return nil
}
