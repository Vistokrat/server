package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestMain(m *testing.M) {
	// Keep the caller's profile store out of every test server. Persistence
	// tests opt in with t.Setenv and their own temporary directory.
	if err := os.Unsetenv("TABLE_DATA"); err != nil {
		panic(err)
	}
	os.Exit(m.Run())
}

type testSeat struct {
	url, token string
	http       *http.Client
	versions   http.Header
}

type testReply struct {
	status  int
	headers http.Header
	body    map[string]any
	err     error
}

func testServer(t *testing.T) string {
	t.Helper()
	url, _ := testServerHub(t)
	return url
}

func testServerHub(t *testing.T) (string, *hub) {
	t.Helper()
	srv, listener, err := start()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := srv.Close(); err != nil {
			t.Error(err)
		}
		if err := cleanTable(srv); err != nil {
			t.Error(err)
		}
	})
	addr, ok := listener.Addr().(*net.TCPAddr)
	if !ok || !addr.IP.IsLoopback() {
		t.Fatal("listener is not loopback-only")
	}
	return "http://" + addr.String() + apiPrefix, srv.Handler.(*hub)
}

func testClient(t *testing.T, url string) testSeat {
	client := &http.Client{
		Transport:     &http.Transport{}, // use the actual loopback listener without a proxy
		Timeout:       12 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	t.Cleanup(client.CloseIdleConnections)
	headers := make(http.Header)
	setProbeHeaders(headers)
	return testSeat{url: url, http: client, versions: headers}
}

// Return errors to the test goroutine so concurrent callers cannot strand the test.
func (c testSeat) post(op, input string) testReply {
	req, err := http.NewRequest(http.MethodPost, c.url+op, strings.NewReader(input))
	if err != nil {
		return testReply{err: err}
	}
	req.Header = c.versions.Clone()
	req.Header.Set("Content-Type", "application/json")
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return testReply{err: err}
	}
	defer resp.Body.Close()
	buf, err := io.ReadAll(io.LimitReader(resp.Body, 65537))
	if err != nil {
		return testReply{err: err}
	}
	r := testReply{status: resp.StatusCode, headers: resp.Header}
	r.err = json.Unmarshal(buf, &r.body)
	return r
}

func (r testReply) expect(t *testing.T, success bool) map[string]any {
	t.Helper()
	if r.err != nil {
		t.Fatal(r.err)
	}
	if success {
		if r.status != 200 || r.body == nil {
			t.Fatalf("want success, got HTTP %d (%v)", r.status, r.body["error"])
		}
	} else {
		reason, _ := r.body["error"].(string)
		if r.status < 400 || r.status > 499 || reason == "" || len(r.body) != 1 {
			t.Fatalf("expected a refusal without a snapshot, got HTTP %d", r.status)
		}
	}
	return r.body
}

func testTable(t *testing.T, url string, n int) ([]testSeat, string) {
	t.Helper()
	return testTableWith(t, url, n, fmt.Sprintf(`{"seats":%d}`, n))
}

func testTableWith(t *testing.T, url string, n int, create string) ([]testSeat, string) {
	t.Helper()
	players := make([]testSeat, n)
	seen := map[string]bool{}
	var code string
	for seat := range players {
		c := testClient(t, url)
		var r map[string]any
		if seat == 0 {
			r = c.post("create", create).expect(t, true)
			code, _ = r["room"].(string)
			if !regexp.MustCompile(`^[0-9]{6}$`).MatchString(code) {
				t.Fatal("expected a six-digit invitation")
			}
		} else {
			r = c.post("join", fmt.Sprintf(`{"room":%q}`, code)).expect(t, true)
		}
		c.token, _ = r["token"].(string)
		if c.token == "" || seen[c.token] || r["room"] != code || r["seat"] != float64(seat) ||
			r["state"] != nil || r["hand"] != nil {
			t.Fatalf("invalid allocation at seat %d", seat)
		}
		seen[c.token] = true
		players[seat] = c
		if seat == 0 {
			waiting := c.post("view", "{}")
			waiting.expect(t, false)
			if waiting.status != http.StatusConflict {
				t.Fatal("expected 409 for incomplete room")
			}
		}
	}
	return players, code
}

type testView struct {
	Seat    int
	Viewer  int
	Names   []string
	Humans  int
	Mode    string
	Closed  bool
	Audited bool
	Rules   struct {
		Profile string
		Target  int
	}
	Ledger   struct{ Pool []int64 }
	Total    []int64
	Deal     int
	Active   []int
	Balances []int64
	Game     *struct {
		Actor   int
		Phase   string
		Hand    []int
		Actions []struct{ ID string }
		Open    []any
		Kitty   []int
	}
}

func (c testSeat) view(t *testing.T, seat, rev int) (testView, string) {
	t.Helper()
	r := c.post("view", "{}").expect(t, true)
	if r["ok"] != true || r["rev"] != float64(rev) {
		t.Fatalf("expected revision %d at seat %d, got %v", rev, seat, r["rev"])
	}
	state, ok := r["state"].(map[string]any)
	if !ok || state["seat"] != float64(seat) {
		t.Fatalf("wrong viewer at seat %d", seat)
	}
	data, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"hands", "solo_hand", "snapshot", "seed", "undealt", "token", "traces", "history", "discard"} {
		if bytes.Contains(data, []byte(`"`+field+`":`)) {
			t.Fatalf("private field %s in snapshot", field)
		}
	}
	var result testView
	if err := json.Unmarshal(data, &result); err != nil {
		t.Fatal(err)
	}
	if result.Viewer != seat || result.Mode != "digital" || !result.Audited ||
		result.Humans != len(result.Names) || len(result.Total) != result.Humans ||
		!slices.Equal(result.Total, result.Balances) || result.Rules.Profile != "sochi" ||
		len(result.Ledger.Pool) != result.Humans {
		t.Fatal("incomplete or inconsistent mobile view")
	}
	for i, name := range result.Names {
		if name != fmt.Sprintf("Игрок %d", i+1) {
			t.Fatalf("unexpected name at seat %d", i)
		}
	}
	return result, string(data)
}

func TestRoomCapacityAndViews(t *testing.T) {
	url := testServer(t)
	outsider := testClient(t, url)
	for _, n := range []int{1, 7} {
		outsider.post("create", fmt.Sprintf(`{"seats":%d}`, n)).expect(t, false)
	}
	for n := 2; n <= 6; n++ {
		t.Run(fmt.Sprintf("%d seats", n), func(t *testing.T) {
			players, code := testTable(t, url, n)
			outsider.post("join", fmt.Sprintf(`{"room":%q}`, code)).expect(t, false)
			cards := map[int]bool{}
			for i, c := range players {
				v, _ := c.view(t, i, 1)
				g := v.Game
				if v.Rules.Target != 20 || g == nil || g.Phase != "bid" || len(v.Active) != min(3, n) || len(g.Kitty)+len(g.Open) != 0 ||
					(len(g.Actions) > 0) != (i == g.Actor) {
					t.Fatalf("invalid bidding view at seat %d", i)
				}
				expected := 0
				if slices.Contains(v.Active, i) {
					expected = 10
				}
				if len(g.Hand) != expected {
					t.Fatalf("seat %d got %d cards instead of %d", i, len(g.Hand), expected)
				}
				for _, id := range g.Hand {
					if id < 0 || id >= 32 || cards[id] {
						t.Fatal("duplicate or invalid private card")
					}
					cards[id] = true
				}
			}
		})
	}
}

func TestSixClientsPlayAndRejectReplay(t *testing.T) {
	url := testServer(t)
	players, code := testTable(t, url, 6)
	before := make([]string, 6)
	first, _ := players[0].view(t, 0, 1)
	actor := first.Game.Actor
	for i, c := range players {
		_, before[i] = c.view(t, i, 1)
	}
	other := players[(actor+1)%6]
	caller := players[actor]
	const firstPass = `{"rev":1,"id":"pass"}`
	outsider := testClient(t, url)
	outsider.post("join", fmt.Sprintf(`{"room":%q}`, code)).expect(t, false)
	for _, token := range []string{"", code, "unknown-token"} {
		outsider.token = token
		outsider.post("view", "{}").expect(t, false)
		outsider.post("act", firstPass).expect(t, false)
	}
	other.post("act", firstPass).expect(t, false)
	other.post("view", fmt.Sprintf(`{"seat":%d}`, actor)).expect(t, false)
	caller.post("act", fmt.Sprintf(`{"rev":1,"id":"pass","seat":%d}`, actor)).expect(t, false)
	caller.post("act", `{"rev":1,"id":"card:99"}`).expect(t, false)
	for i, c := range players {
		_, after := c.view(t, i, 1)
		if after != before[i] {
			t.Fatalf("rejection changed seat %d", i)
		}
	}

	replies := make(chan testReply, 2)
	startRace := make(chan struct{})
	for range 2 {
		go func() { <-startRace; replies <- caller.post("act", firstPass) }()
	}
	close(startRace)
	a, b := <-replies, <-replies
	if a.status != 200 {
		a, b = b, a
	}
	checkMutation(t, a, 2)
	b.expect(t, false)
	caller.post("act", firstPass).expect(t, false)
	// The next actor would have a valid pass, but cannot reuse an old revision.
	v, _ := players[0].view(t, 0, 2)
	players[v.Game.Actor].post("act", firstPass).expect(t, false)

	for rev := 2; rev <= 33; rev++ {
		board, _ := players[0].view(t, 0, rev)
		if board.Game == nil {
			t.Fatalf("deal ended early at revision %d", rev)
		}
		seat := board.Game.Actor
		v, _ := players[seat].view(t, seat, rev)
		id := "pass"
		if rev > 3 {
			id = ""
			for _, choice := range v.Game.Actions {
				if strings.HasPrefix(choice.ID, "card:") {
					id = choice.ID
					break
				}
			}
			if id == "" {
				t.Fatalf("no legal card at revision %d", rev)
			}
		}
		checkMutation(t, players[seat].post("act", fmt.Sprintf(`{"rev":%d,"id":%q}`, rev, id)), rev+1)
	}
	final, _ := players[0].view(t, 0, 34)
	var sum int64
	for _, score := range final.Balances {
		sum += score
	}
	if len(final.Balances) != 6 || sum != 0 || slices.Max(final.Balances) == 0 {
		t.Fatal("missing or unbalanced all-pass score")
	}
	for i, c := range players {
		v, _ := c.view(t, i, 34)
		if v.Game != nil || !slices.Equal(v.Balances, final.Balances) {
			t.Fatalf("inconsistent result at seat %d", i)
		}
	}
	players[1].post("next", `{"rev":34}`).expect(t, false)
	checkMutation(t, players[0].post("next", `{"rev":34}`), 35)
	for i, c := range players {
		next, _ := c.view(t, i, 35)
		if next.Deal != 2 || next.Game == nil || next.Game.Phase != "bid" || slices.Equal(next.Active, first.Active) ||
			!slices.Equal(next.Balances, final.Balances) {
			t.Fatalf("incorrect rotation or score at seat %d", i)
		}
	}
}

func TestPrivatePairDiscard(t *testing.T) {
	players, _ := testTable(t, testServer(t), 6)
	var initial [6][]int
	var declarer, foreign int
	for i, player := range players {
		v, _ := player.view(t, i, 1)
		initial[i] = v.Game.Hand
		declarer = v.Game.Actor
		if i != declarer && len(initial[i]) == 10 {
			foreign = initial[i][0]
		}
	}
	act := func(seat, rev int, id string) testReply {
		return players[seat].post("act", fmt.Sprintf(`{"rev":%d,"id":%q}`, rev, id))
	}
	for i, bid := range []string{"bid:0", "pass", "pass"} {
		board, _ := players[0].view(t, 0, i+1)
		checkMutation(t, act(board.Game.Actor, i+1, bid), i+2)
	}
	kitty, _ := players[declarer].view(t, declarer, 4)
	if kitty.Game.Phase != "kitty" || len(kitty.Game.Kitty) != 2 || len(initial[declarer]) != 10 {
		t.Fatal("expected a public two-card kitty and a ten-card hand")
	}
	checkMutation(t, act(declarer, 4, "take"), 5)
	full := slices.Concat(initial[declarer], kitty.Game.Kitty)
	slices.Sort(full)
	var before [6]string
	for i, player := range players {
		v, raw := player.view(t, i, 5)
		before[i] = raw
		g := v.Game
		if g.Phase != "discard" || g.Actor != declarer || len(g.Open) != 0 || !slices.Equal(g.Kitty, kitty.Game.Kitty) {
			t.Fatalf("unexpected public cards or turn at seat %d", i)
		}
		if i != declarer {
			if len(g.Actions) != 0 || !slices.Equal(g.Hand, initial[i]) {
				t.Fatalf("private choices or cards visible at seat %d", i)
			}
			continue
		}
		if !slices.Equal(g.Hand, full) || len(g.Actions) != 12 {
			t.Fatal("declarer did not receive exactly twelve discard choices")
		}
		for j, card := range full {
			if g.Actions[j].ID != fmt.Sprintf("card:%d", card) {
				t.Fatal("discard choices differ from the cards held")
			}
		}
	}

	// Choose two private cards, never the exposed kitty. A leak would disclose new information.
	x, y := initial[declarer][9], initial[declarer][0]
	pair := func(a, b int) string { return fmt.Sprintf("discard:%d:%d", a, b) }
	for _, invalid := range []string{pair(x, x), pair(x, foreign), pair(foreign, y)} {
		act(declarer, 5, invalid).expect(t, false)
		for i, player := range players {
			_, after := player.view(t, i, 5)
			if after != before[i] {
				t.Fatalf("refused discard changed seat %d", i)
			}
		}
	}
	checkMutation(t, act(declarer, 5, pair(x, y)), 6)
	expected := slices.DeleteFunc(full, func(card int) bool { return card == x || card == y })
	for i, player := range players {
		v, raw := player.view(t, i, 6)
		g := v.Game
		if g.Phase != "order" || g.Actor != declarer || len(g.Open) != 0 || !slices.Equal(g.Kitty, kitty.Game.Kitty) {
			t.Fatalf("wrong state after discard at seat %d", i)
		}
		if i == declarer {
			if len(g.Hand) != 10 || !slices.Equal(g.Hand, expected) || !slices.ContainsFunc(g.Actions, func(a struct{ ID string }) bool { return a.ID == "order:0" }) {
				t.Fatal("incorrect hand or contract options after discard")
			}
			continue
		}
		// All spectator fields, including bids and public cards, must remain identical.
		public := func(snapshot string) map[string]any {
			var state map[string]any
			if err := json.Unmarshal([]byte(snapshot), &state); err != nil {
				t.Fatal(err)
			}
			game := state["game"].(map[string]any)
			delete(game, "phase")
			delete(game, "title")
			return state
		}
		if !reflect.DeepEqual(public(before[i]), public(raw)) {
			t.Fatalf("discard leaked at seat %d", i)
		}
	}
	checkMutation(t, act(declarer, 6, "order:0"), 7)
}

func checkMutation(t *testing.T, r testReply, rev int) {
	t.Helper()
	fields := r.expect(t, true)
	if len(fields) != 2 || fields["ok"] != true || fields["rev"] != float64(rev) {
		t.Fatalf("invalid acknowledgement at revision %d", rev)
	}
}

func TestLobbyAdmissionAndCancellation(t *testing.T) {
	url := testServer(t)
	host, guest := testClient(t, url), testClient(t, url)
	for _, bad := range []string{"0", "-1", "101", "null", "true", "1.5", `"1"`} {
		host.post("create", `{"seats":3,"target":`+bad+"}").expect(t, false)
	}
	r := host.post("create", `{"seats":3,"target":100}`).expect(t, true)
	code := r["room"].(string)
	host.token = r["token"].(string)
	guest.post("lobby", "{}").expect(t, false)
	guest.post("join", `{"room":"00000x"}`).expect(t, false)
	guest.post("join", `{"room":"`+code+`","seat":0}`).expect(t, false)
	l := host.post("lobby", "{}").expect(t, true)
	if l["seat"] != 0.0 || l["members"] != 1.0 || l["seats"] != 3.0 ||
		l["target"] != 100.0 || !reflect.DeepEqual(l["names"], []any{"Игрок 1"}) ||
		l["room"] != code || len(l) != 6 {
		t.Fatal("lobby exposed another field or silently changed")
	}
	r = guest.post("join", `{"room":"`+code+`"}`).expect(t, true)
	guest.token = r["token"].(string)
	for seat, c := range []testSeat{host, guest} {
		l = c.post("lobby", "{}").expect(t, true)
		if l["members"] != 2.0 || l["seat"] != float64(seat) ||
			!reflect.DeepEqual(l["names"], []any{"Игрок 1", "Игрок 2"}) || len(l) != 6 {
			t.Fatal("wrong lobby after guest joined")
		}
		c.post("view", "{}").expect(t, false)
		c.post("act", `{"rev":1,"id":"pass"}`).expect(t, false)
	}
	guest.post("leave", "{}").expect(t, false)
	host.post("leave", "{}").expect(t, true)
	for _, c := range []testSeat{host, guest} {
		c.post("lobby", "{}").expect(t, false)
		c.post("view", "{}").expect(t, false)
	}
	guest.post("join", `{"room":"`+code+`"}`).expect(t, false)
}

func TestAdmissionRecoveryAndCommittedStart(t *testing.T) {
	url, h := testServerHub(t)
	client := testClient(t, url)
	for _, invalid := range []string{"null", "false", "1", `""`, `"abc"`,
		fmt.Sprintf("%q", strings.Repeat("C", 32)), fmt.Sprintf("%q", strings.Repeat("x", 32)),
		fmt.Sprintf("%q", strings.Repeat("0", 33))} {
		client.post("create", `{"seats":2,"request":`+invalid+"}").expect(t, false)
		client.post("join", `{"room":"111111","request":`+invalid+"}").expect(t, false)
	}
	hostID, guestID := strings.Repeat("a", 32), strings.Repeat("b", 32)
	create := fmt.Sprintf(`{"seats":2,"target":1,"request":%q}`, hostID)
	host := client.post("create", create).expect(t, true)
	room := host["room"].(string)
	if !reflect.DeepEqual(host, client.post("create", create).expect(t, true)) {
		t.Fatal("retry allocated another room or host credential")
	}
	checkConflict := func(op, payload string) {
		t.Helper()
		result := client.post(op, payload)
		if result.expect(t, false)["error"] != "request_conflict" || result.status != 409 {
			t.Fatal("expected admission conflict")
		}
	}
	checkConflict("create", fmt.Sprintf(`{"seats":3,"target":1,"request":%q}`, hostID))
	checkConflict("create", fmt.Sprintf(`{"seats":2,"request":%q}`, hostID))
	checkConflict("join", fmt.Sprintf(`{"room":%q,"request":%q}`, room, hostID))

	// Commit the engine event but withhold its reply from the admission path.
	// A second new event would fail here, leaving the last seat unreachable.
	h.Lock()
	table := h.rooms[room]
	err := h.startGame(table)
	h.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	h.Lock()
	before, err := h.readSeat(h.players[host["token"].(string)])
	clear(table.cache)
	h.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	join := fmt.Sprintf(`{"room":%q,"request":%q}`, room, guestID)
	results := make(chan testReply, 2)
	for range 2 {
		go func() { results <- client.post("join", join) }()
	}
	guest := (<-results).expect(t, true)
	retry := (<-results).expect(t, true)
	if !reflect.DeepEqual(guest, retry) || guest["seat"] != 1.0 || guest["token"] == host["token"] ||
		!reflect.DeepEqual(host, client.post("create", create).expect(t, true)) {
		t.Fatal("retry after filling the room did not recover the same seat")
	}
	checkConflict("join", fmt.Sprintf(`{"room":"invalid","request":%q}`, guestID))
	client.post("join", fmt.Sprintf(`{"room":%q}`, room)).expect(t, false)
	client.token = guest["token"].(string)
	client.view(t, 1, 1)
	client.token = host["token"].(string)
	after := client.post("view", "{}").expect(t, true)
	// The engine snapshot is augmented with the server's initial voting state.
	if !reflect.DeepEqual(after["control"], map[string]any{
		"generation": float64(0), "used": false, "pausedMs": float64(0), "vote": nil,
	}) {
		t.Fatal("unexpected initial control state after admission retry")
	}
	delete(after, "control")
	var original map[string]any
	if json.Unmarshal(before.data, &original) != nil || !reflect.DeepEqual(original, after) {
		t.Fatal("start retry changed the original deal")
	}
}

func advanceClock(h *hub, elapsed time.Duration) {
	h.Lock()
	defer h.Unlock()
	instant := h.now().Add(elapsed)
	h.now = func() time.Time { return instant }
}

func TestIdleExpiryAndCancellationRevokeRetries(t *testing.T) {
	url, h := testServerHub(t)
	advanceClock(h, 0)
	client := testClient(t, url)
	create := fmt.Sprintf(`{"seats":3,"request":%q}`, strings.Repeat("1", 32))
	join := func(code string) string {
		return fmt.Sprintf(`{"room":%q,"request":%q}`, code, strings.Repeat("2", 32))
	}
	first := client.post("create", create).expect(t, true)
	code := first["room"].(string)
	client.post("join", join(code)).expect(t, true)
	client.token = first["token"].(string)
	client.post("leave", "{}").expect(t, true)
	client.post("join", join(code)).expect(t, false)
	replacement := client.post("create", create).expect(t, true)
	if replacement["token"] == first["token"] {
		t.Fatal("cancelled host recovered an invalidated seat")
	}
	code = replacement["room"].(string)
	guest := client.post("join", join(code)).expect(t, true)
	client.token = guest["token"].(string)
	active, _ := testTable(t, url, 2)
	advanceClock(h, 4*time.Hour-time.Second)
	active[0].view(t, 0, 1)
	advanceClock(h, time.Second)
	expired := client.post("lobby", "{}")
	if expired.expect(t, false)["error"] != "invalid_session" {
		t.Fatal("idle room remained accessible")
	}
	client.post("join", join(code)).expect(t, false)
	active[1].view(t, 1, 1)
	advanceClock(h, 4*time.Hour)
	active[0].post("view", "{}").expect(t, false)
	h.Lock()
	defer h.Unlock()
	if len(h.players) != 0 || len(h.rooms) != 0 {
		t.Fatal("room, seat or retry credentials survived expiry")
	}
}

func TestCachedViewsAreSeatLocalAndInvalidatedOnAmbiguousFailure(t *testing.T) {
	url, h := testServerHub(t)
	seats, _ := testTable(t, url, 3)
	var before [3]string
	var actor int
	for i, c := range seats {
		v, raw := c.view(t, i, 1)
		before[i], actor = raw, v.Game.Actor
	}
	h.Lock()
	original := h.engine
	h.engine = filepath.Join(h.dir, "missing-engine.exe")
	h.Unlock()
	// No command is needed to serve a repeated read at the same revision.
	for i, c := range seats {
		_, raw := c.view(t, i, 1)
		if raw != before[i] {
			t.Fatalf("cached view changed at seat %d", i)
		}
	}
	bad := seats[actor].post("act", `{"rev":1,"id":"pass"}`)
	if bad.err != nil || bad.status != 503 || bad.body["error"] != "refresh_view" {
		t.Fatal("bridge failure was not reported")
	}
	for _, c := range seats {
		fail := c.post("view", "{}")
		if fail.err != nil || fail.status != 503 || fail.body["error"] != "view_unavailable" {
			t.Fatal("ambiguous write left a stale response cached")
		}
	}
	h.Lock()
	h.engine = original
	h.Unlock()
	for i, c := range seats {
		_, raw := c.view(t, i, 1)
		if raw != before[i] {
			t.Fatalf("unexecuted command changed seat %d", i)
		}
	}
}

func TestSixClientsCloseShortPool(t *testing.T) {
	for _, goal := range []int{1, 2} {
		t.Run(fmt.Sprintf("target_%d", goal), func(t *testing.T) {
			playShortPool(t, goal)
		})
	}
}

func playShortPool(t *testing.T, goal int) {
	url, h := testServerHub(t)
	advanceClock(h, 0)
	players, _ := testTableWith(t, url, 6, fmt.Sprintf(`{"seats":6,"target":%d}`, goal))
	players[0].post("leave", "{}").expect(t, false)
	rev := 1
	seen := map[int]bool{}
	for deal := 1; deal <= 6; deal++ {
		first, _ := players[0].view(t, 0, rev)
		if first.Deal != deal || first.Rules.Target != goal || first.Game == nil || seen[first.Game.Actor] {
			t.Fatalf("bad rotation or pool on deal %d", deal)
		}
		seen[first.Game.Actor] = true
		// The larger goal gives everyone a contract. For the one-point goal,
		// overflow can help other players and close the pool earlier.
		t.Logf("deal %d: active seats %v, declarer %d", deal, first.Active, first.Game.Actor)
		for _, id := range []string{"bid:0", "pass", "pass", "take", "discard", "order:0", "pass", "pass"} {
			view, _ := players[0].view(t, 0, rev)
			if view.Game == nil {
				t.Fatalf("deal %d ended before %s", deal, id)
			}
			actor := view.Game.Actor
			if id == "discard" {
				own, _ := players[actor].view(t, actor, rev)
				if len(own.Game.Hand) != 12 {
					t.Fatal("missing kitty")
				}
				id = fmt.Sprintf("discard:%d:%d", own.Game.Hand[0], own.Game.Hand[11])
			}
			checkMutation(t, players[actor].post("act", fmt.Sprintf(`{"rev":%d,"id":%q}`, rev, id)), rev+1)
			rev++
		}
		outcome, _ := players[0].view(t, 0, rev)
		for seat, c := range players {
			v, _ := c.view(t, seat, rev)
			if v.Game != nil || v.Closed != outcome.Closed || !slices.Equal(v.Balances, outcome.Balances) ||
				!slices.Equal(v.Ledger.Pool, outcome.Ledger.Pool) {
				t.Fatalf("inconsistent settlement after deal %d at seat %d", deal, seat)
			}
			if outcome.Closed && v.Ledger.Pool[seat] != int64(goal*2) {
				t.Fatalf("unfilled pool for seat %d", seat)
			}
		}
		next := players[0].post("next", fmt.Sprintf(`{"rev":%d}`, rev))
		if outcome.Closed {
			if goal == 2 && deal != 6 {
				t.Fatal("two-point pool closed before all seats played")
			}
			next.expect(t, false)
			players[0].view(t, 0, rev)
			advanceClock(h, 15*time.Minute-time.Second)
			players[5].view(t, 5, rev)
			advanceClock(h, time.Second)
			players[0].view(t, 0, rev)
			advanceClock(h, 15*time.Minute)
			for _, c := range players {
				if c.post("view", "{}").expect(t, false)["error"] != "invalid_session" {
					t.Fatal("closed game retained credentials past its idle limit")
				}
			}
			return
		} else {
			checkMutation(t, next, rev+1)
			rev++
		}
	}
	t.Fatal("short pool failed to close after all six players had a contract")
}

func TestLocalRequestBoundary(t *testing.T) {
	c := testClient(t, testServer(t))
	for _, tc := range []struct {
		host, origin, content string
		status                int
	}{
		{"wrong.invalid", "", "application/json", 403},
		{"", "https://wrong.invalid", "application/json", 403},
		{"", "", "text/plain", 400},
		{"", "", "application/json; charset=latin-1", 400},
		{"", "", "application/json; charset=utf-8", 200},
	} {
		req, err := http.NewRequest(http.MethodPost, c.url+"create", strings.NewReader(`{"seats":3}`))
		if err != nil {
			t.Fatal(err)
		}
		if tc.host != "" {
			req.Host = tc.host
		}
		if tc.origin != "" {
			req.Header.Set("Origin", tc.origin)
		}
		req.Header.Set("Content-Type", tc.content)
		setProbeHeaders(req.Header)
		response, err := c.http.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		if response.StatusCode != tc.status {
			t.Fatalf("local request %+v returned HTTP %d", tc, response.StatusCode)
		}
	}
}
