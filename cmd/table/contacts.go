package main

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// A relationship has a single durable record, keyed by an unordered pair of
// public IDs. Neither the game's seat token nor the profile credential belongs
// here. Contacts, presence and chat never enter the room's public projection.
type connection struct {
	By   string `json:"by"`
	To   string `json:"to"`
	Kind string `json:"kind"`
}

type addressBook struct {
	Version int                      `json:"version"`
	Links   contactIndex[connection] `json:"links"`
	Visible contactIndex[bool]       `json:"visible"`
}

var errContactFormat = errors.New("invalid contact format")

// Each field is mandatory exactly once, with its canonical spelling. Go's
// default struct decoder also accepts "Kind" after "kind" and keeps the last.
func (b *addressBook) UnmarshalJSON(raw []byte) error {
	var next addressBook
	fields := map[string]any{"version": &next.Version, "links": &next.Links, "visible": &next.Visible}
	if !contactFields(raw, fields) || next.Version != contactsVersion {
		return errContactFormat
	}
	*b = next
	return nil
}

func (c *connection) UnmarshalJSON(raw []byte) error {
	var next connection
	if !contactFields(raw, map[string]any{"by": &next.By, "to": &next.To, "kind": &next.Kind}) {
		return errContactFormat
	}
	*c = next
	return nil
}

func contactFields(raw []byte, fields map[string]any) bool {
	return readContactObject(raw, func(name string, d *json.Decoder) bool {
		if fields[name] == nil || d.Decode(fields[name]) != nil {
			return false
		}
		delete(fields, name)
		return true
	}) && len(fields) == 0
}

// A pair or visibility entry cannot override an earlier one, even if the
// second spelling uses JSON escapes for the same key.
type contactIndex[T any] map[string]T

func (index *contactIndex[T]) UnmarshalJSON(raw []byte) error {
	next := make(contactIndex[T])
	ok := readContactObject(raw, func(name string, d *json.Decoder) bool {
		var value T
		if _, exists := next[name]; exists || d.Decode(&value) != nil {
			return false
		}
		next[name] = value
		return true
	})
	if !ok {
		return errContactFormat
	}
	*index = next
	return nil
}

func readContactObject(raw []byte, field func(string, *json.Decoder) bool) bool {
	d := json.NewDecoder(bytes.NewReader(raw))
	if first, err := d.Token(); err != nil || first != json.Delim('{') {
		return false
	}
	for d.More() {
		key, err := d.Token()
		name, ok := key.(string)
		if err != nil || !ok || !field(name, d) {
			return false
		}
	}
	last, err := d.Token()
	return err == nil && last == json.Delim('}')
}

type presence struct {
	at     time.Time
	active bool
}
type quota struct {
	since time.Time
	count int
}
type socialState struct {
	path          string
	book          addressBook
	pulses        map[string]presence
	requests      map[string]quota
	sends         map[string]quota
	conversations map[string]*conversation
	nextSweep     time.Time
}

const (
	contactsVersion = 1
	maxLinks        = 40000
	maxFriends      = 48
	maxRequests     = 16
	maxBlocks       = 64
)

func pairKey(a, b string) string {
	if a > b {
		a, b = b, a
	}
	return a + ":" + b
}

func (l connection) relation(me string) string {
	if me != l.By && me != l.To {
		return ""
	}
	switch l.Kind {
	case "friend":
		return "friend"
	case "request":
		if l.By == me {
			return "outgoing"
		}
		return "incoming"
	case "block":
		if l.By == me {
			return "blocked"
		}
		return ""
	case "both":
		return "blocked"
	}
	return ""
}

func (b addressBook) counts(id string) map[string]int {
	count := make(map[string]int)
	for _, link := range b.Links {
		if rel := link.relation(id); rel != "" {
			count[rel]++
		}
	}
	return count
}

func loadSocial(profiles profileBook) (socialState, error) {
	s := socialState{
		book:   addressBook{Version: contactsVersion, Links: make(map[string]connection), Visible: make(map[string]bool)},
		pulses: make(map[string]presence), requests: make(map[string]quota), sends: make(map[string]quota),
		conversations: make(map[string]*conversation),
	}
	if profiles.file == "" {
		return s, nil
	}
	s.path = filepath.Join(filepath.Dir(profiles.file), "contacts-v1.json")
	var data *addressBook
	// Absence is a clean first start. Null or a partial record must not drop
	// a block list or change visibility settings silently.
	if err := readProfileFile(s.path, &data); err != nil {
		return s, errors.New("invalid contact storage")
	}
	if data == nil {
		if _, err := os.Lstat(s.path); os.IsNotExist(err) {
			return s, nil
		}
		return s, errors.New("invalid contact storage")
	}
	if data.Visible == nil || data.Links == nil || len(data.Links) > maxLinks {
		return s, errors.New("invalid contact book")
	}
	known := map[string]bool{}
	for _, p := range profiles.entries {
		known[p.ID] = true
	}
	for id, show := range data.Visible {
		if !known[id] || !show {
			return s, errors.New("invalid visibility")
		}
	}
	totals := make(map[string]int)
	for key, l := range data.Links {
		if l.By == l.To || !known[l.By] || !known[l.To] || key != pairKey(l.By, l.To) || !slices.Contains([]string{"friend", "request", "block", "both"}, l.Kind) {
			return s, errors.New("invalid relationship")
		}
		for _, id := range []string{l.By, l.To} {
			rel := l.relation(id)
			if rel == "" {
				continue
			}
			idx := id + rel
			totals[idx]++
			limit := map[string]int{"friend": maxFriends, "blocked": maxBlocks, "outgoing": maxRequests, "incoming": maxRequests}[rel]
			if totals[idx] > limit {
				return s, errors.New("contact limits exceeded")
			}
		}
	}
	s.book = *data
	return s, nil
}

func (s *socialState) persist(next addressBook) error {
	if len(next.Links) > maxLinks {
		return errors.New("social capacity reached")
	}
	if s.path != "" {
		if err := writeProfileFile(s.path, next); err != nil {
			return err
		}
	}
	s.book = next
	return nil
}

// One quota per authenticated sender. No text, key or network address in logs.
func allowSocial(table map[string]quota, id string, now time.Time, limit int, span time.Duration) bool {
	v := table[id]
	if v.since.IsZero() || now.Sub(v.since) >= span {
		v = quota{since: now}
	}
	if v.count >= limit {
		return false
	}
	v.count++
	table[id] = v
	return true
}

type contactsRequest struct {
	ProfileKey string
	Action     string
	Peer       string
}

type pulseRequest struct {
	ProfileKey string
	Active     *bool
}

func (s *socialState) status(id string, now time.Time) string {
	if !s.book.Visible[id] {
		return "hidden"
	}
	v, exists := s.pulses[id]
	if !exists {
		return "offline"
	}
	age := now.Sub(v.at)
	switch {
	case v.active && age < time.Minute:
		return "online"
	case age < 15*time.Minute:
		return "recent"
	case age < time.Hour:
		return "hour"
	case age < 24*time.Hour:
		return "day"
	default:
		return "offline"
	}
}

func (h *hub) pulse(w http.ResponseWriter, req pulseRequest) {
	owner, ok := h.identify(w, req.ProfileKey, false)
	if !ok {
		return
	}
	if req.Active == nil {
		reject(w, 400, "invalid_json")
		return
	}
	id := h.book.entries[owner].ID
	if h.social.book.Visible[id] {
		h.social.pulses[id] = presence{h.now(), *req.Active}
	}
	json.NewEncoder(w).Encode(map[string]bool{"ok": true})
}

func (h *hub) contacts(w http.ResponseWriter, req contactsRequest) {
	owner, ok := h.identify(w, req.ProfileKey, false)
	if !ok {
		return
	}
	me, other := h.book.entries[owner].ID, req.Peer
	s := &h.social
	now := h.now()
	switch req.Action {
	case "list", "show", "hide":
		if other != "" {
			reject(w, 400, "invalid_json")
			return
		}
		if req.Action != "list" {
			show := req.Action == "show"
			if s.book.Visible[me] != show {
				next := s.book
				next.Visible = maps.Clone(next.Visible)
				if show {
					next.Visible[me] = true
				} else {
					delete(next.Visible, me)
				}
				if s.persist(next) != nil {
					reject(w, 503, "unavailable")
					return
				}
			}
			// Consent is durable. Presence requires a separate foreground
			// heartbeat, even if the client exits before receiving this reply.
			if !show {
				delete(s.pulses, me)
			}
		}
	default:
		if !playerID.MatchString(other) || me == other {
			reject(w, 400, "invalid_peer")
			return
		}
		if req.Action == "request" && !allowSocial(s.requests, me, now, 12, time.Minute) {
			reject(w, 429, "social_limit")
			return
		}
		known := false
		for _, p := range h.book.entries {
			if p.ID == other {
				known = true
				break
			}
		}
		if !known {
			reject(w, 404, "contact_unavailable")
			return
		}
		key := pairKey(me, other)
		old := s.book.Links[key]
		rel := old.relation(me)
		var nextLink connection
		mine := s.book.counts(me)
		switch req.Action {
		case "request":
			if old.Kind != "" {
				reject(w, 404, "contact_unavailable")
				return
			}
			if mine["outgoing"] >= maxRequests || mine["friend"] >= maxFriends || s.book.counts(other)["incoming"] >= maxRequests {
				reject(w, 409, "social_limit")
				return
			}
			nextLink = connection{me, other, "request"}
		case "accept":
			if rel != "incoming" {
				reject(w, 409, "no_request")
				return
			}
			if mine["friend"] >= maxFriends || s.book.counts(other)["friend"] >= maxFriends {
				reject(w, 409, "social_limit")
				return
			}
			nextLink = connection{me, other, "friend"}
		case "cancel", "decline", "remove":
			need := map[string]string{"cancel": "outgoing", "decline": "incoming", "remove": "friend"}
			if rel != need[req.Action] {
				reject(w, 409, "contact_changed")
				return
			}
		case "block":
			if rel == "blocked" {
				reject(w, 409, "contact_changed")
				return
			}
			if mine["blocked"] >= maxBlocks {
				reject(w, 409, "social_limit")
				return
			}
			nextLink = connection{me, other, "block"}
			if old.Kind == "block" {
				nextLink.Kind = "both"
			}
		case "unblock":
			if rel != "blocked" {
				reject(w, 409, "contact_changed")
				return
			}
			if old.Kind == "both" {
				nextLink = connection{other, me, "block"}
			}
		default:
			reject(w, 400, "invalid_json")
			return
		}
		next := s.book
		next.Links = maps.Clone(next.Links)
		if nextLink.Kind == "" {
			delete(next.Links, key)
		} else {
			next.Links[key] = nextLink
		}
		if s.persist(next) != nil {
			reject(w, 503, "unavailable")
			return
		}
		// A new friendship between the same IDs must never revive the old channel.
		delete(s.conversations, key)
	}
	h.writeContacts(w, me, now)
}

func (h *hub) writeContacts(w http.ResponseWriter, me string, now time.Time) {
	s := &h.social
	names := make(map[string]string)
	for _, p := range h.book.entries {
		names[p.ID] = p.Nick
	}
	list := []map[string]any{}
	for key, l := range s.book.Links {
		rel := l.relation(me)
		if rel == "" {
			continue
		}
		peer := l.To
		if peer == me {
			peer = l.By
		}
		row := map[string]any{"id": peer, "relation": rel}
		if rel != "blocked" {
			row["nick"] = names[peer]
		}
		if rel == "friend" {
			chat := s.conversations[key]
			if chat == nil {
				chat = &conversation{channel: rand.Text()}
				s.conversations[key] = chat
			}
			chat.prune(now)
			row["channel"] = chat.channel
			row["unread"] = chat.unread(me)
			row["status"] = s.status(peer, now)
		}
		list = append(list, row)
	}
	slices.SortFunc(list, func(a, b map[string]any) int { return strings.Compare(a["id"].(string), b["id"].(string)) })
	json.NewEncoder(w).Encode(map[string]any{"contacts": list, "visible": s.book.Visible[me]})
}
