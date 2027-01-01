package main

import (
	"crypto/rand"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	messageLifetime     = 24 * time.Hour
	historyLimit        = 50
	channelLimit        = 256
	serviceMessageLimit = 4096
)

type messagesRequest struct {
	ProfileKey string
	Peer       string
	Channel    string
	Text       *string
	Request    requestID
	Seen       string
}

// Intentionally private types. Only the four explicitly projected fields
// below may be sent to a device. No message is written to the profile file.
type chatLine struct {
	id, from, text string
	request        requestID
	at             time.Time
	read           bool
}
type receipt struct {
	from    string
	request requestID
	at      time.Time
}
type conversation struct {
	channel string
	lines   []chatLine
	retired []receipt
}

func (chat *conversation) prune(now time.Time) {
	chat.lines = slices.DeleteFunc(chat.lines, func(m chatLine) bool { return !now.Before(m.at.Add(messageLifetime)) })
	chat.retired = slices.DeleteFunc(chat.retired, func(r receipt) bool { return !now.Before(r.at.Add(messageLifetime)) })
}

func (chat *conversation) unread(me string) int {
	count := 0
	for _, m := range chat.lines {
		if m.from != me && !m.read {
			count++
		}
	}
	return count
}

func (s *socialState) sweep(now time.Time) {
	if now.Before(s.nextSweep) {
		return
	}
	s.nextSweep = now.Add(time.Minute)
	for _, chat := range s.conversations {
		chat.prune(now)
	}
	for id, p := range s.pulses {
		if now.Sub(p.at) >= 24*time.Hour {
			delete(s.pulses, id)
		}
	}
	for id, q := range s.requests {
		if now.Sub(q.since) >= time.Minute {
			delete(s.requests, id)
		}
	}
	for id, q := range s.sends {
		if now.Sub(q.since) >= time.Minute {
			delete(s.sends, id)
		}
	}
}

func validChatText(text string) bool {
	if text == "" || strings.TrimSpace(text) != text || !utf8.ValidString(text) || utf8.RuneCountInString(text) > 240 {
		return false
	}
	for _, r := range text {
		if unicode.IsControl(r) || r == utf8.RuneError || unicode.Is(unicode.Bidi_Control, r) || r == '\u2028' || r == '\u2029' {
			return false
		}
	}
	// Keep a full response below the client transport's 64 KiB cap even
	// after JSON escaping of angle brackets, ampersands and quotation marks.
	encoded, err := json.Marshal(text)
	return err == nil && len(encoded) <= 1024
}

func (h *hub) messages(w http.ResponseWriter, req messagesRequest) {
	owner, ok := h.identify(w, req.ProfileKey, false)
	if !ok {
		return
	}
	me := h.book.entries[owner].ID
	s := &h.social
	key := pairKey(me, req.Peer)
	chat := s.conversations[key]
	if !playerID.MatchString(req.Peer) || me == req.Peer || s.book.Links[key].relation(me) != "friend" || chat == nil || req.Channel != chat.channel {
		reject(w, 403, "chat_unavailable")
		return
	}
	now := h.now()
	chat.prune(now)
	if req.Text != nil || req.Request != "" {
		if req.Seen != "" || req.Text == nil || req.Request == "" || !validChatText(*req.Text) {
			reject(w, 400, "bad_message")
			return
		}
		for _, m := range chat.lines {
			if m.from == me && m.request == req.Request {
				if m.text != *req.Text {
					reject(w, 409, "message_conflict")
					return
				}
				chat.view(w, me, m.id)
				return
			}
		}
		for _, used := range chat.retired {
			if used.from == me && used.request == req.Request {
				reject(w, 409, "message_conflict")
				return
			}
		}
		if !allowSocial(s.sends, me, now, 8, 10*time.Second) {
			reject(w, 429, "social_limit")
			return
		}
		size := 0
		for _, other := range s.conversations {
			size += len(other.lines) + len(other.retired)
		}
		if size >= serviceMessageLimit || len(chat.lines)+len(chat.retired) >= channelLimit {
			reject(w, 429, "chat_limit")
			return
		}
		if len(chat.lines) == historyLimit {
			first := chat.lines[0]
			// A successful send must not silently discard an unread line.
			// Its recipient can acknowledge it or let it expire normally.
			if !first.read {
				reject(w, 409, "chat_inbox_full")
				return
			}
			chat.retired = append(chat.retired, receipt{first.from, first.request, first.at})
			chat.lines = slices.Delete(chat.lines, 0, 1)
		}
		id := rand.Text()
		chat.lines = append(chat.lines, chatLine{id: id, from: me, text: *req.Text, request: req.Request, at: now})
		chat.view(w, me, id)
		return
	}
	if req.Seen != "" {
		// Mark only the displayed prefix. A new arrival during the read stays new.
		index := slices.IndexFunc(chat.lines, func(m chatLine) bool { return m.id == req.Seen })
		if index < 0 {
			reject(w, 409, "message_expired")
			return
		}
		for i := range chat.lines[:index+1] {
			if chat.lines[i].from != me {
				chat.lines[i].read = true
			}
		}
	}
	chat.view(w, me, "")
}

func (chat *conversation) view(w http.ResponseWriter, me, accepted string) {
	lines := make([]map[string]any, 0, len(chat.lines))
	for _, line := range chat.lines {
		lines = append(lines, map[string]any{"id": line.id, "mine": line.from == me, "text": line.text, "at": line.at.Unix()})
	}
	result := map[string]any{"messages": lines, "channel": chat.channel, "unread": chat.unread(me)}
	if accepted != "" {
		result["accepted"] = accepted
	}
	json.NewEncoder(w).Encode(result)
}
