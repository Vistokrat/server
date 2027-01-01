// A local transport prototype. The game state and the rules live in Rust.
package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math/big"
	"mime"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	roomIdleLimit   = 4 * time.Hour
	closedIdleLimit = 15 * time.Minute
)

type room struct {
	council
	id            string
	startEvent    string
	code          string
	seats         int
	target        int
	rules         rulePin
	members       int
	names         []string
	cache         map[int]snapshot
	confirmedRev  int64 // Retain the high-water mark across failed reads and cleanup.
	activeAt      time.Time
	pendingNextAt time.Time
	recheckAt     time.Time
	closed        bool
	levels        []int
	owners        [6]string
	invites       map[string]time.Time
	random, early bool
}
type snapshot struct {
	view wireReply
	data []byte
}
type player struct {
	table     *room
	seat      int
	admission admission
}

// An admission ID is a credential for retrying the original request. Keep it
// only on the in-memory seat; revoking the seat also revokes recovery.
type requestID string

var validRequestID = regexp.MustCompile(`^[0-9a-f]{32}$`)

func (id *requestID) UnmarshalJSON(data []byte) error {
	var s string
	if json.Unmarshal(data, &s) != nil || !validRequestID.MatchString(s) {
		return errors.New("invalid request ID")
	}
	*id = requestID(s)
	return nil
}

type admission struct {
	id requestID
	// Either the complete create parameters, or a room code for joining.
	seats               int
	target              string
	room                string
	owner, invite, bots string
	random, fill        bool
}

type hub struct {
	sync.Mutex
	authority    string
	engine, dir  string
	engineOutput func(context.Context, []byte) ([]byte, error)
	newRoomRules int
	book         profileBook
	social       socialState
	retryAt      time.Time
	search       map[string]waitingPlayer
	cancelled    map[string]time.Time
	rooms        map[string]*room
	players      map[string]player
	now          func() time.Time
}
type wireReply struct {
	OK      bool            `json:"ok"`
	Rev     int64           `json:"rev"`
	Engine  string          `json:"engine"`
	Edition int             `json:"rules_version"`
	Rules   json.RawMessage `json:"rules"`
	State   *struct {
		Rules    json.RawMessage `json:"rules"`
		Seat     *int            `json:"seat"`
		Viewer   *int            `json:"viewer"`
		Audited  bool            `json:"audited"`
		Active   []int           `json:"active"`
		Balances []int           `json:"balances"`
		Names    []string        `json:"names"`
		Humans   int             `json:"humans"`
		Game     *struct {
			Tricks  []int  `json:"tricks"`
			Phase   string `json:"phase"`
			Actor   int    `json:"actor"`
			Actions []struct {
				ID string `json:"id"`
			} `json:"actions"`
		} `json:"game"`
		Closed bool `json:"closed"`
	} `json:"state"`
}

var errNoEngineReply = errors.New("engine reply unavailable")
var errViewRevision = errors.New("unconfirmed seat revision")

func (h *hub) runEngine(ctx context.Context, data []byte) ([]byte, error) {
	cmd := exec.CommandContext(ctx, h.engine)
	cmd.Dir = h.dir
	cmd.Stdin = bytes.NewReader(data)
	return cmd.Output()
}

// Only the server constructs engine commands. An independent timeout lets the
// transaction finish even if the client drops out while a move is committed.
func (h *hub) call(edition int, req map[string]any) (wireReply, []byte, error) {
	var reply wireReply
	req["engine"] = serverEngine
	req["rules_version"] = edition
	// Startup retries reuse a room-scoped event. Moves are guarded by revision.
	if req["op"] == "act" || req["op"] == "next" || req["op"] == "online_round" || req["op"] == "online_end" {
		req["token"] = rand.Text()
	}
	data, err := json.Marshal(req)
	if err != nil {
		return reply, nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	send := h.engineOutput
	if send == nil {
		send = h.runEngine
	}
	out, err := send(ctx, data)
	// Rust journals the token and the exact command in one transaction. Only
	// retry a missing transport reply, once, within the original time budget.
	if req["op"] == "next" && len(out) == 0 && ctx.Err() == nil && !errors.Is(err, context.DeadlineExceeded) {
		out, err = send(ctx, data)
	}
	// A partial next response may follow a committed write. Do not retry
	// nonempty output. Require the exact new revision via a separate read.
	if len(out) == 0 || (req["op"] == "next" && !json.Valid(out)) {
		return reply, nil, errNoEngineReply
	}
	if err != nil {
		return reply, nil, err
	}
	if err = json.Unmarshal(out, &reply); err != nil {
		return reply, nil, err
	}
	if !reply.OK || reply.Rev <= 0 {
		return reply, nil, errors.New("engine rejected operation")
	}
	return reply, out, nil
}

func decode(w http.ResponseWriter, r *http.Request, target any) bool {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2048))
	d.DisallowUnknownFields()
	var raw json.RawMessage
	if d.Decode(&raw) != nil || len(raw) == 0 || raw[0] != '{' || d.Decode(&struct{}{}) != io.EOF {
		return false
	}
	if !validFields(raw) {
		return false
	}
	fields := json.NewDecoder(bytes.NewReader(raw))
	fields.DisallowUnknownFields()
	return fields.Decode(target) == nil
}
func reject(w http.ResponseWriter, status int, code string) {
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]string{"error": code})
}

// Invitations identify a single lobby. They are never engine IDs or seat credentials.
func (h *hub) invitation() (string, error) {
	for {
		n, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
		if err != nil {
			return "", err
		}
		code := fmt.Sprintf("%06d", n.Int64())
		if h.rooms[code] == nil {
			return code, nil
		}
	}
}

// Membership, expiration and admission retries all run under the same lock.
func (h *hub) removeRoom(t *room) {
	delete(h.rooms, t.code)
	h.revokeSeats(t)
}

func (h *hub) revokeSeats(t *room) {
	for credential, member := range h.players {
		if member.table == t {
			delete(h.players, credential)
		}
	}
}

func (h *hub) expireIdle() {
	now := h.now()
	h.social.sweep(now)
	h.pruneQueue(now)
	// This sweep also runs from the server ticker, even with no clients.
	// The journal outlives the room and contains no seat credentials.
	if len(h.book.pending) != 0 && !now.Before(h.retryAt) {
		h.retryAt = now.Add(time.Minute)
		if err := h.retrySettlements(); err != nil {
			log.Print("profile settlement still pending")
		}
	}
	for _, t := range h.rooms {
		// A lost next reply can leave less than a minute on the old lease.
		// Reconcile once before revoking the seats, even between retries.
		atCutoff := !t.pendingNextAt.IsZero() && now.Sub(t.activeAt) >= roomIdleLimit
		if atCutoff || (!t.recheckAt.IsZero() && !now.Before(t.recheckAt)) {
			if !t.recheckAt.IsZero() {
				t.recheckAt = now.Add(time.Minute)
			}
			if _, err := h.readSeat(player{table: t, seat: 0}); err != nil {
				log.Print("post-move result still unavailable")
			}
		}
		limit := roomIdleLimit
		if _, pending := h.book.pending[t.id]; t.closed || pending {
			limit = closedIdleLimit
		}
		if now.Sub(t.activeAt) >= limit {
			if !t.recheckAt.IsZero() {
				// Revoke expired access, but keep the owner bindings and
				// engine ID until a validated result can replace them.
				t.pendingNextAt = time.Time{}
				h.revokeSeats(t)
				continue
			}
			h.removeRoom(t)
		}
	}
}

func (h *hub) acknowledge(w http.ResponseWriter, p player, token string) {
	// Only the first admission and real changes extend a profile's lease.
	// Reconnecting or polling cannot keep an abandoned seat locked forever.
	if p.admission.owner == "" || p.table.activeAt.IsZero() {
		p.table.activeAt = h.now()
	}
	json.NewEncoder(w).Encode(map[string]any{"room": p.table.code, "token": token, "seat": p.seat})
}

func (h *hub) retryAdmission(w http.ResponseWriter, a admission, v clientVersion) bool {
	if a.id == "" {
		return false
	}
	for _, q := range h.search {
		if q.form.id == a.id && q.form != a {
			reject(w, 409, "request_conflict")
			return true
		}
	}
	// At most 16 rooms of six seats. No second index of credentials to evict.
	for token, p := range h.players {
		if p.admission.id != a.id {
			continue
		}
		if p.admission != a {
			reject(w, 409, "request_conflict")
		} else if v.accept(w, p.table.rules.edition) {
			h.acknowledge(w, p, token)
		}
		return true
	}
	return false
}

func (h *hub) startGame(t *room) error {
	// The SQLite commit may have succeeded even if the bridge timed out.
	// Rust recognises this same event and returns the original game on retry.
	if t.startEvent == "" {
		return errors.New("missing room start event")
	}
	request := map[string]any{"op": "new", "game": t.id,
		"rev": 0, "names": t.names, "humans": t.humans(), "manual": false, "dealer": 0,
		"rules": json.RawMessage(t.rules.preset)}
	if len(t.levels) > 0 {
		request["ai_v1"] = t.levels
	}
	request["token"] = t.startEvent
	_, _, err := h.call(t.rules.edition, request)
	if err != nil || t.owners[0] != "" {
		if h.confirmStart(t) {
			return nil
		}
		return errors.New("unconfirmed start")
	}
	return nil
}

// A local timeout can follow a committed start. Only acknowledge it when
// the authoritative snapshot exactly matches the pending lobby, including
// its last name. This private projection never leaves the server.
func (h *hub) confirmStart(t *room) bool {
	v, _, err := h.call(t.rules.edition, map[string]any{"op": "table", "game": t.id, "seat": 0})
	if err != nil || v.Rev != 1 || v.State == nil || !v.State.Audited ||
		v.State.Seat == nil || *v.State.Seat != 0 || v.State.Viewer == nil || *v.State.Viewer != 0 ||
		v.State.Humans != t.humans() || !slices.Equal(v.State.Names, t.names) {
		return false
	}
	preset, err := normalizedRules(v.State.Rules, t.target)
	return err == nil && preset == t.rules.preset
}

// Called only under the hub lock, after authenticating the seat. A successful
// write changes every player's view, including the seats waiting out a deal.
func (h *hub) readSeat(p player) (snapshot, error) {
	if cached, ok := p.table.cache[p.seat]; ok && cached.view.Rev >= p.table.confirmedRev {
		return cached, nil
	}
	return h.freshSeat(p, 0)
}

// Reject a stale projection before it can populate the cache or settle a pool.
// Ordinary reads also respect any write already acknowledged by Rust.
func (h *hub) freshSeat(p player, expected int64) (snapshot, error) {
	view, data, err := h.call(p.table.rules.edition, map[string]any{"op": "table", "game": p.table.id, "seat": p.seat})
	if err == nil && (view.Rev < p.table.confirmedRev || (expected != 0 && view.Rev != expected)) {
		return snapshot{}, errViewRevision
	}
	if err != nil || view.State == nil || !view.State.Audited ||
		view.State.Seat == nil || *view.State.Seat != p.seat ||
		view.State.Viewer == nil || *view.State.Viewer != p.seat ||
		view.State.Humans != p.table.humans() || !slices.Equal(view.State.Names, p.table.names) {
		return snapshot{}, errors.New("invalid seat projection")
	}
	preset, err := normalizedRules(view.State.Rules, p.table.target)
	if err != nil || preset != p.table.rules.preset {
		return snapshot{}, errors.New("Rust projection does not match room rules")
	}
	// No other write can run until a fresh projection resolves this next.
	// Credit the original attempt only if Rust advanced exactly once.
	if !p.table.pendingNextAt.IsZero() {
		if view.Rev == p.table.confirmedRev+1 && p.table.pendingNextAt.After(p.table.activeAt) {
			p.table.activeAt = p.table.pendingNextAt
		}
		p.table.pendingNextAt = time.Time{}
	}
	p.table.confirmedRev = view.Rev
	current := snapshot{view: view, data: data}
	// If an early-end command failed before committing, its next fresh
	// projection is still open. A later natural result must remain eligible.
	if !view.State.Closed {
		p.table.early = false
	}
	if view.State.Closed {
		if err := h.settle(p.table, view.State.Balances); err != nil {
			if _, queued := h.book.pending[p.table.id]; queued {
				// The profile retry now owns the complete result.
				p.table.recheckAt = time.Time{}
			}
			return snapshot{}, err
		}
	}
	p.table.recheckAt = time.Time{}
	p.table.cache[p.seat] = current
	return current, nil
}

func (h *hub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if r.Host != h.authority || len(r.Header.Values("Origin")) != 0 {
		reject(w, 403, "local_only")
		return
	}
	media, params, parseErr := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if r.Method != "POST" || r.URL.RawQuery != "" || parseErr != nil || media != "application/json" ||
		len(r.Header.Values("Content-Type")) != 1 ||
		(len(params) != 0 && (len(params) != 1 || !strings.EqualFold(params["charset"], "utf-8"))) {
		reject(w, 400, "post_json_required")
		return
	}
	client, reason := negotiate(r)
	if reason != "" {
		incompatible(w, reason)
		return
	}
	var create newTable
	var join guest
	var profile profileRequest
	var contacts contactsRequest
	var pulse pulseRequest
	var messages messagesRequest
	var resume struct{ ProfileKey string }
	var match matchRequest
	var fill struct{ Members int }
	var cancel cancelRequest
	var act struct {
		Rev        int64
		ID         string
		Generation int64
	}
	var next struct{ Rev, Generation int64 }
	var propose proposal
	var cast ballot
	var target any
	switch r.URL.Path {
	case apiPrefix + "status":
		target = &struct{}{}
	case apiPrefix + "create":
		target = &create
	case apiPrefix + "join":
		target = &join
	case apiPrefix + "profile":
		target = &profile
	case apiPrefix + "friends":
		target = &contacts
	case apiPrefix + "pulse":
		target = &pulse
	case apiPrefix + "messages":
		target = &messages
	case apiPrefix + "resume":
		target = &resume
	case apiPrefix + "match":
		target = &match
	case apiPrefix + "fill":
		target = &fill
	case apiPrefix + "cancel":
		target = &cancel
	case apiPrefix + "view", apiPrefix + "lobby", apiPrefix + "leave", apiPrefix + "invite", apiPrefix + "revoke":
		target = &struct{}{}
	case apiPrefix + "act":
		target = &act
	case apiPrefix + "next":
		target = &next
	case apiPrefix + "propose":
		target = &propose
	case apiPrefix + "vote":
		target = &cast
	default:
		reject(w, 404, "unknown_operation")
		return
	}
	if !decode(w, r, target) {
		reject(w, 400, "invalid_json")
		return
	}
	if r.URL.Path == apiPrefix+"status" {
		// A reachability check never creates a profile or reserves a seat.
		if len(r.Header.Values("Authorization")) != 0 {
			reject(w, 400, "invalid_profile")
			return
		}
		h.Lock()
		rules := h.newRoomRules
		h.Unlock()
		if client.accept(w, rules) {
			json.NewEncoder(w).Encode(map[string]bool{"ok": true})
		}
		return
	}
	// Serialize the membership check, seat view and revision change together.
	// This prototype trades throughput for a deterministic order across clients.
	h.Lock()
	defer h.Unlock()
	if r.Context().Err() != nil {
		return
	}
	h.expireIdle()
	switch r.URL.Path {
	case apiPrefix + "friends", apiPrefix + "pulse", apiPrefix + "messages":
		if len(r.Header.Values("Authorization")) > 0 {
			reject(w, 400, "invalid_profile")
			return
		}
		if !client.accept(w, h.newRoomRules) {
			return
		}
		switch target {
		case &contacts:
			h.contacts(w, contacts)
		case &pulse:
			h.pulse(w, pulse)
		case &messages:
			h.messages(w, messages)
		}
		return
	case apiPrefix + "resume":
		h.resume(w, resume.ProfileKey, client)
		return
	case apiPrefix + "profile":
		if client.accept(w, h.newRoomRules) {
			h.profile(w, profile)
		}
		return
	case apiPrefix + "match":
		h.match(w, match, client)
		return
	case apiPrefix + "cancel":
		h.cancel(w, cancel, client)
		return
	case apiPrefix + "create":
		h.create(w, create, client)
		return
	case apiPrefix + "join":
		h.join(w, join, client)
		return
	}
	key, found := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	p, exists := h.players[key]
	if !found || !exists || len(r.Header.Values("Authorization")) != 1 {
		reject(w, 401, "invalid_session")
		return
	}
	if !client.accept(w, p.table.rules.edition) {
		return
	}
	switch r.URL.Path {
	case apiPrefix + "fill":
		h.fill(w, p, fill.Members)
		return
	case apiPrefix + "invite", apiPrefix + "revoke":
		h.invitationAction(w, p, r.URL.Path == apiPrefix+"revoke")
		return
	case apiPrefix + "lobby":
		t := p.table
		if p.admission.owner == "" {
			t.activeAt = h.now()
		}
		data := map[string]any{
			"room": t.code, "seat": p.seat, "seats": t.seats, "target": t.target, "members": t.members, "names": t.names[:t.members],
		}
		if t.owners[0] != "" {
			data["players"] = h.publicPlayers(t, t.members)
			data["humans"] = t.humans()
			data["levels"] = append([]int{}, t.levels...)
			if len(t.levels) != 0 {
				data["botNames"] = t.names[t.humans():]
			}
			if p.mayFill() && t.members < t.humans() {
				data["canFill"] = true
			}
		}
		json.NewEncoder(w).Encode(data)
		return
	case apiPrefix + "leave":
		if p.seat != 0 || p.table.members == p.table.seats {
			reject(w, 409, "cannot_leave")
			return
		}
		h.removeRoom(p.table)
		json.NewEncoder(w).Encode(map[string]bool{"ok": true})
		return
	}
	if p.table.members != p.table.seats {
		reject(w, 409, "waiting")
		return
	}
	current, err := h.readSeat(p)
	if err != nil {
		reject(w, 503, "view_unavailable")
		return
	}
	now := h.now()
	p.table.expireControls(now)
	switch r.URL.Path {
	case apiPrefix + "view":
		if p.admission.owner == "" {
			p.table.activeAt = now
		}
		h.writeView(w, p, current, now)
		return
	case apiPrefix + "propose":
		h.propose(w, p, current.view, propose, now)
		return
	case apiPrefix + "vote":
		h.cast(w, p, current.view, cast, now)
		return
	}
	if p.table.blocked(w) {
		return
	}
	generation := act.Generation
	if r.URL.Path == apiPrefix+"next" {
		generation = next.Generation
	}
	if p.table.generation != generation {
		reject(w, 409, "stale_revision")
		return
	}
	view := current.view
	cmd := map[string]any{"game": p.table.id, "rev": view.Rev}
	game := view.State.Game
	if r.URL.Path == apiPrefix+"next" {
		if next.Rev != view.Rev || p.seat != 0 || game != nil || view.State.Closed {
			reject(w, 409, "cannot_deal")
			return
		}
		cmd["op"] = "next"
	} else {
		if act.Rev != view.Rev {
			reject(w, 409, "stale_revision")
			return
		}
		if game == nil || game.Actor != p.seat {
			reject(w, 403, "wrong_turn")
			return
		}
		allowed := false
		if game.Phase == "discard" {
			// The engine offers individual cards for highlighting. Only send the
			// complete pair so a discarded card cannot be committed on its own.
			pair := strings.Split(act.ID, ":")
			if len(pair) == 3 && pair[0] == "discard" && pair[1] != pair[2] {
				first, second := false, false
				for _, a := range game.Actions {
					first = first || a.ID == "card:"+pair[1]
					second = second || a.ID == "card:"+pair[2]
				}
				allowed = first && second
			}
		} else {
			for _, a := range game.Actions {
				if a.ID == act.ID && a.ID != "" {
					allowed = true
					break
				}
			}
		}
		if !allowed || act.ID == "claim" {
			reject(w, 422, "illegal_action")
			return
		}
		cmd["op"] = "act"
		cmd["id"] = act.ID
	}
	h.commit(w, p, view, cmd)
}

func (h *hub) commit(w http.ResponseWriter, p player, view wireReply, cmd map[string]any) {
	// Invalidate even on an ambiguous timeout. The SQLite write might have
	// committed just before the bridge stopped responding.
	clear(p.table.cache)
	if p.table.owners[0] != "" {
		p.table.recheckAt = h.now().Add(time.Minute)
	}
	if cmd["op"] == "online_end" {
		p.table.early = true
	}
	expected := view.Rev + 1
	changed, _, err := h.call(p.table.rules.edition, cmd)
	// While the hub lock is held, only this next can advance the room.
	// Missing or truncated replies require an independently validated read.
	uncertain := cmd["op"] == "next" && errors.Is(err, errNoEngineReply)
	if uncertain {
		p.table.pendingNextAt = h.now()
	} else {
		if err != nil || changed.Rev != expected {
			if cmd["op"] == "next" {
				log.Print("next: invalid engine acknowledgement")
			}
			reject(w, 503, "refresh_view")
			return
		}
		p.table.confirmedRev = changed.Rev
		p.table.activeAt = h.now()
	}
	// The write acknowledgement has no game data. Prime the actor's next read
	// so final scores expire on time even if everyone closes the app instantly.
	// A journaled result can still be acknowledged during a profile outage.
	if _, err := h.freshSeat(p, expected); err != nil {
		if uncertain {
			log.Print("next: missing reply and no matching projection")
			reject(w, 503, "refresh_view")
			return
		}
		log.Print("post-move view unavailable; retry scheduled")
		if errors.Is(err, errViewRevision) {
			reject(w, 503, "refresh_view")
			return
		}
		if _, pending := h.book.pending[p.table.id]; p.table.owners[0] != "" && (!pending || h.book.unlogged) {
			// An unreadable projection can hide a final move. Only a
			// durable result can substitute for the failed post-move read.
			reject(w, 503, "refresh_view")
			return
		}
	}
	json.NewEncoder(w).Encode(map[string]any{"ok": true, "rev": expected})
}

func start() (*http.Server, net.Listener, error) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, nil, err
	}
	return startWithListener(listener)
}

func startWithListener(listener net.Listener) (*http.Server, net.Listener, error) {
	addr, ok := listener.Addr().(*net.TCPAddr)
	if !ok || !addr.IP.IsLoopback() {
		listener.Close()
		return nil, nil, errors.New("only a loopback listener is supported")
	}
	return serveTable(listener, addr.String())
}

// Docker translates the destination address. The client authority must still
// be the exact loopback endpoint, never a value taken from forwarding headers.
func serveTable(listener net.Listener, authority string) (*http.Server, net.Listener, error) {
	engine, base := os.Getenv("TABLE_ENGINE"), os.Getenv("TABLE_TMP")
	if !filepath.IsAbs(engine) || !filepath.IsAbs(base) {
		listener.Close()
		return nil, nil, errors.New("use server/run.ps1")
	}
	if stat, err := os.Stat(engine); err != nil || !stat.Mode().IsRegular() {
		listener.Close()
		return nil, nil, errors.New("missing Rust adapter")
	}
	book, err := loadProfiles(os.Getenv("TABLE_DATA"))
	if err != nil {
		listener.Close()
		return nil, nil, err
	}
	social, err := loadSocial(book)
	if err != nil {
		listener.Close()
		return nil, nil, err
	}
	dir, err := os.MkdirTemp(base, "room-")
	if err == nil {
		err = os.WriteFile(filepath.Join(dir, ".local-table"), nil, 0600)
	}
	if err != nil {
		listener.Close()
		return nil, nil, err
	}
	h := &hub{authority: authority, dir: dir, engine: engine, newRoomRules: defaultRules,
		book: book, social: social, search: map[string]waitingPlayer{}, cancelled: map[string]time.Time{},
		rooms: make(map[string]*room), players: make(map[string]player), now: time.Now}
	if err := h.retrySettlements(); err != nil {
		log.Print("restored pending profile results; retry scheduled")
	}
	s := &http.Server{Handler: h, ReadHeaderTimeout: 2 * time.Second, ReadTimeout: 4 * time.Second, WriteTimeout: 20 * time.Second,
		IdleTimeout: 15 * time.Second, MaxHeaderBytes: 8192}
	done := make(chan struct{})
	go func() {
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-ticker.C:
				h.Lock()
				h.expireIdle()
				h.Unlock()
			}
		}
	}()
	go func() {
		defer close(done)
		if err := s.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("local server stopped: %v", err)
		}
	}()
	return s, listener, nil
}

// Remove only the fixed files in this process's own disposable table directory.
func cleanTable(s *http.Server) error {
	h := s.Handler.(*hub)
	h.Lock()
	defer h.Unlock()
	if filepath.Dir(h.dir) != filepath.Clean(os.Getenv("TABLE_TMP")) ||
		!strings.HasPrefix(filepath.Base(h.dir), "room-") {
		return errors.New("unexpected session path")
	}
	if _, err := os.Stat(filepath.Join(h.dir, ".local-table")); err != nil {
		return err
	}
	// Try every outstanding projection immediately, even before its next
	// scheduled retry. SQLite may still be the only copy of a final result.
	var unresolved error
	for _, t := range h.rooms {
		if !t.recheckAt.IsZero() {
			if _, err := h.readSeat(player{table: t, seat: 0}); err != nil && !t.recheckAt.IsZero() {
				unresolved = errors.Join(unresolved, fmt.Errorf("unconfirmed game result: %w", err))
			}
		}
	}
	if err := h.retrySettlements(); err != nil && h.book.unlogged {
		unresolved = errors.Join(unresolved, fmt.Errorf("pending results could not be persisted: %w", err))
	}
	if unresolved != nil {
		return unresolved
	}
	for _, name := range []string{"preferans.sqlite", "preferans.sqlite-wal", "preferans.sqlite-shm", "preferans.sqlite-journal", ".local-table"} {
		if err := os.Remove(filepath.Join(h.dir, name)); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return os.Remove(h.dir)
}

func run(srv *http.Server, _ net.Listener, err error) {
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println("https://" + srv.Handler.(*hub).authority + strings.TrimSuffix(apiPrefix, "/"))
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(stop)
	select {
	case <-stop:
	case <-localStop:
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err = srv.Shutdown(ctx); err != nil {
		err = errors.Join(err, srv.Close())
	}
	if err = errors.Join(err, cleanTable(srv)); err != nil {
		log.Fatal(err)
	}
}
