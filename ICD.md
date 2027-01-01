# Vistokrat server interface control document (ICD)

**English** · [Русский](ICD.ru.md)

Server `0.3.0` accepts mobile `0.1.16+33` and the previous `0.1.15` for play over HTTPS `/v2`. New social routes and `/fill` require `0.1.16`. The earlier public server `0.2.1` does not accept `0.1.16`. Finish games before replacing it. Stopping the server closes its temporary rooms.

The [engine pin](engine.rev) is `v0.1.1+2`. Android `0.1.15+31`, `0.1.15+32` and `0.1.16+33` use `0.1.1` on the wire. Go passes `engine` set to `0.1.1+2` on every private Rust call. A build suffix in `X-Vistokrat-Engine` fails before seat allocation.

The HTTPS interface below requires a [separate lab APK](HOWTOINSTALL.md#4-client) with your server’s public certificate. The public APK supports offline play and has no local server CA. Its automatic GitHub update check and user confirmation in the Android system installer are independent of `/v2`.

## Mobile client → Go

The base URL is `https://127.0.0.1:18655/v2`. The client trusts the public root certificate for its local server. Use TLS 1.3, POST, one `Content-Type: application/json` header and a single UTF-8 JSON object of at most 2048 bytes. The server rejects query parameters, unknown fields, a different Host or an Origin header. JSON responses carry `Cache-Control: no-store`.

### Compatibility on every request

Send the four base headers exactly once. Add the feature headers required by the route. The server validates version headers before decoding the body. These declarations describe compatibility and cannot prove the identity or integrity of the client.

| Header | Request | Successful response |
| --- | --- | --- |
| `X-Vistokrat-App` | `0.1.16` or `0.1.15` without build number or local suffix | Omitted |
| `X-Vistokrat-Engine` | `0.1.0` or `0.1.1` | `0.1.1` |
| `X-Vistokrat-Protocol` | `2` | `2` |
| `X-Vistokrat-Rules` | `1` | The room’s pinned edition, currently `1` |
| `X-Vistokrat-Update` | Omitted | `recommended` for client engine `0.1.0`, otherwise `current` |
| `X-Vistokrat-Server` | Omitted | `0.3.0` |
| `X-Vistokrat-Engine-Build` | Omitted | `0.1.1+2` |
| `X-Vistokrat-Friends` | `1` on `/friends`, `/pulse`, `/messages` | `1` |
| `X-Vistokrat-Chat` | `1` on `/messages` | `1` |
| `X-Vistokrat-Fill` | `1` on `/fill` | `1` |

The `0.1.16` transport sends an anonymous `POST /v2/status` before each operation, including recovery. Send only `{}` with the base headers and no `Authorization`. A successful reply contains `{"ok":true}` and the response headers above. It creates no profile, queue entry or seat. The client checks the server release, engine, rules, protocol and the versions needed by the next route before sending a profile key, seat token or message. This check is separate from authentication.

The two wire engines can play together. A recommendation does not block play. Missing required headers, duplicate or unsupported versions and incompatible capabilities fail with HTTP 426. This includes optional feature headers if supplied. Older `/v1` clients must upgrade. Do not retry with invented versions.

### Operations

Admission returns `room` (six digits), `seat` (a zero-based index) and `token`. Seat operations require one `Authorization: Bearer <token>` header. Do not log this header, device secrets, invitations, request IDs or private snapshots. Keep contact lists, channels, messages and profile keys out of logs too.

| Path after `/v2` | Body | Result |
| --- | --- | --- |
| `/create` | `seats` 2–6, optional `target` 1–100 (default 20), `request`, optional `profileKey` and `bots` array | Host takes seat 0. Bots require a profile. |
| `/join` | `request` and either `room` or `invite`, with `profileKey` for profiled tables | The last human starts a Sochi game |
| `/lobby` | `{}` | `room, seat, seats, target, members, names` |
| `/fill` | `members` from the last lobby, with host bearer | Start the private table with bots in all open seats. Returns `{"ok":true}`. |
| `/leave` | `{}` | Only the host can close an unfilled room. All seat credentials are revoked |
| `/view` | `{}` | `ok, rev, state, control` for the caller’s seat |
| `/act` | `rev, generation, id` | An action available to the current player |
| `/next` | `rev, generation` | Only the host can advance after a completed deal |
| `/propose` | `rev, generation, kind` and, for `round`, `tricks` | A `pause`, `round` or `end` proposal |
| `/vote` | `rev, id, yes` | A vote on the proposal identified by `id`. The `yes` field is a Boolean |

For room admission, the client generates a `request` ID of 32 lowercase hexadecimal characters. This ID is mandatory for matching and cancellation. Without it, anonymous admission cannot be recovered. Retry the same attempt with the original ID and exact set of fields. Changing the parameters under the same ID returns `409 request_conflict`. A room code alone cannot reclaim a seat. To reconnect with a stored token, request `/lobby` and, once play starts, `/view`.

Before sending an admission, Android stores the request and its parameters in the protected seat file. After a validated reply the seat replaces the request atomically. After a restart the player can retry the same request or explicitly discard it. No moves are stored for replay.

The client separates seats, online identities and searches by local player ID. Only the original `main` player can recover an older installation-wide record. On shared devices that player must confirm the transfer. Switching local players is not authentication. If the protected file is full, a new reservation fails without erasing any existing one. Protected owner files now use `{"version":1,"owners":{…}}`. The client accepts unversioned older records and refuses unknown versions before overwriting or clearing them.

The engine owns `rev`. Voting and pause state use `control.generation`. Players cannot move while a vote or pause is active. The `control` object includes `used` for the caller’s seat, `pausedMs` and `vote`. During a vote, `vote` contains `id, kind, by, yes, no, needed, mine, leftMs` and, when allocating tricks, `tricks`. See the [voting rules](LINUX.md#voting).

Send the current integer `generation` on every `/act`, `/next` and `/propose`. Legacy clients may omit it on `/act` and `/next` only. Omission there means zero, so a later generation returns `409 stale_revision`. A missing generation on `/propose` always returns `409 stale_revision`. Explicit `null` on any of these routes returns `400 invalid_json`. A move resets proposal cooldowns for the new position.

Send both distinct cards in a single discard action, `discard:<первая>:<вторая>`. Replace the two placeholders with the first and second card IDs. A `claim` action requires a `round` vote. Supply the final trick counts for every seat in `tricks`. The counts must sum to 10 and preserve all tricks already won. Action responses contain `ok` and `rev`. Request `/view` again to obtain an updated snapshot.

### Profiles, invitations and matchmaking

Use a fresh device secret `profileKey` of 64 random lowercase hexadecimal characters. The server stores its digest and returns a public 12-character ID. Anyone with the key can recover the seat and rename the player. Keep it in protected storage. A nickname or ID cannot authenticate a player. The same key authorizes social operations.

| Path after `/v2` | Body | Result |
| --- | --- | --- |
| `/profile` | `profileKey`, optional `nick` | Read a profile. Supply a nickname to create or rename it outside a room or queue. An unknown key without a nickname returns `404 profile_missing`. |
| `/resume` | `profileKey` | Active admission for this profile, including a lost join response, or `{"active":false}`. |
| `/invite` | `{}` with host bearer | A single-use `invite` valid for 15 minutes. A private profile room can issue one per vacant human seat. Further requests return `409 invite_limit`. |
| `/revoke` | `{}` with host bearer | Cancel all outstanding links for this room. Admitted players keep their seats. |
| `/match` | `profileKey, request, seats, bots` | Repeat the same request while `{"waiting":true}`. Once matched, receive an admission. Here `bots` is a required Boolean. |
| `/cancel` | `profileKey, request` | `{"ok":true}` or an admission if the match already formed. |

Use 1–16 characters for `nick`. English and Russian letters, digits, internal spaces, periods, underscores and hyphens are allowed. Include a letter or digit. Profiles expose `id, nick, rating, played, wins, practice, botPlayed, botWins, friendly, friendPlayed, friendWins`. Ratings start at 1200. Human matchmaking uses `rating`, private human tables use `friendly`, any game with bots uses `practice`. A sole highest score earns a win. Only a natural game close updates statistics, once for all participants, based on the engine’s final balances and opponents’ strength. Anonymous tables do not count.

A profile may hold one seat or one queue entry. Joining a profiled host requires a profile. An invite is consumed only on admission. Retry a lost response using the original request and profile or call `/resume`. A private host may request up to `seats - 1` bots. Levels 0–3 are fixed, −1 selects a level from the host’s practice history. The lobby adds `humans` (planned human seats), `levels` and `players` for profiled tables. Bot seats appear after humans at game start with a null player. The view also exposes `players`, `levels` and `rated` alongside `state`.

A private host with a profile can use `POST /v2/fill` when `canFill` is true in `/lobby`. Pass the current `members`, not the vacancy count. No 15-second delay applies here. Existing bot levels stay fixed. New bots adapt to the seated players’ practice records. The server chooses names from a fixed list and exposes `botNames` with the `Бот · ` prefix. It preserves those names on reconnect and revokes unused invitations on success. Reload `/lobby` after a lost reply. A guest receives `403 cannot_fill`. A changed count returns `409 lobby_changed` or `409 full` if play already started. A failed engine start returns `503 engine_unavailable` and leaves the previous lobby intact.

Matchmaking uses a target of 10 and equal seat counts. Each pair must fit a 100-point window that grows by 20 per second of their shorter wait, capped at 140 seconds. Poll within 45 seconds to retain the queue entry. After 15 seconds, vacant seats can go to adaptive bots only if each selected human opted in and waited the full delay. Code entry is closed for matched tables. Only humans vote. Trick allocation by vote requires a private table with no bots.

Profile rooms expire after four hours without table activity. Reading the lobby or a hand and restoring an existing admission do not extend that time. A new seat, invitation operation, move or valid vote counts as activity. Finished tables retain their results for 15 minutes. A guest who goes back to the menu keeps the seat. The waiting host can close the room. Starting another game while someone is absent requires the existing table to end or expire.

Run [checks/check_players.dart](checks/check_players.dart) against a dedicated local test server with its public root passed as `PREF_ONLINE_ROOT` to Dart. It creates temporary players, checks six seats and the rejected seventh, tests admission recovery, queues and cancellation, and plays a mixed game to completion. Use a disposable player database.

### Friends and messages

Use an existing `profileKey` in the JSON body. Supplying a seat bearer here returns `400 invalid_profile`. A malformed key gets the same error. A well-formed unknown key gets `404 profile_missing`. A peer is another player’s public ID of 12 characters from `A–Z` and `2–7`. Neither the room code nor the ID grants access.

| POST path | Body fields | Result |
| --- | --- | --- |
| `/v2/friends` | `profileKey, action` and `peer` for operations on another player | `visible, contacts` after the operation |
| `/v2/pulse` | `profileKey, active` (Boolean) | `{"ok":true}`. Recorded only when sharing is enabled |
| `/v2/messages` | `profileKey, peer, channel` plus optional fields below | `channel, unread, messages` and `accepted` on send |

**Relationships.** Use `list`, `show` or `hide` without a peer. Send `request` to an ID. Only the recipient may `accept` or `decline`. The sender can `cancel` a pending request. Either friend may `remove` the other. A `block` ends any friendship or pending request. Each side can `unblock` only its own block. Unblocking restores neither friendship nor message history. Blocking does not hide public table records.

Every contact has `id, relation`. Incoming and outgoing requests carry `nick`. Your own `blocked` records omit nicknames. A person blocked by you cannot see that link unless they also blocked you. Only a `friend` receives `nick, channel, unread, status`. There are at most 48 friends, 16 requests per direction and 64 blocks per player. Each sender has 12 request attempts per minute.

**Presence.** Sharing starts off (`hidden`). A `show` action gives consent without marking the player online. An active pulse less than a minute old means `online`. An inactive pulse ends that status immediately. Other visits are rounded to `recent` under 15 minutes, `hour` under one hour, `day` under 24 hours, then `offline`. No pulse also means `offline` when sharing is enabled. `hide` drops the pulse. Friends never receive a precise visit timestamp.

**Chat.** Read with just the three required fields. Each line contains `id, mine, text, at` (Unix seconds). To mark received lines through the last displayed ID, add `seen`. To send instead, add `text` and a new `request` of 32 lowercase hexadecimal characters. Send plain text on one line, without outer whitespace, control characters or bidi controls. The limits are 240 Unicode code points and 1,024 bytes for the JSON-encoded string. Eight new sends per 10 seconds are allowed per sender.

A successful send returns the message ID in `accepted`. Retry with the identical request and text on the same channel. Reusing an ID with different text or after eviction returns `409 message_conflict` while the receipt survives. An expired `seen` returns `409 message_expired`. Refresh the thread before acknowledging it. Nonfriends, blocked users and stale channels get `403 chat_unavailable`.

**Retention.** TLS protects transport. The server can read message text and provides no end-to-end encryption. The server keeps messages in RAM for up to 24 hours and at most 50 lines per pair. At capacity, a new send replaces the oldest line if already read. If the first is unread, the server returns `409 chat_inbox_full`. Duplicate protection retains a receipt without text until the original lifetime expires. Messages and receipts together count toward limits of 256 per channel and 4,096 per server. Removal, blocking or server restart drops the channel and history for both players.

When `TABLE_DATA` is set, `contacts-v1.json` holds schema `version: 1`, `links` and `visible`. It includes requests, friendships, blocks and consent. Pulses, chat text and receipts stay out of this file. A missing file starts an empty book. A malformed file, duplicate fields or an unsupported version stops startup without replacing the file. Test with [three synthetic profiles](checks/check_contacts.dart).

## Errors and retries

Error responses have a single `error` field, for example `{"error":"wrong_turn"}`. Check the HTTP status first.

| Status | Example | Recovery |
| --- | --- | --- |
| 400 | `invalid_json`, `bad_capacity`, `bad_target` | Correct the request |
| 401 | `invalid_session` | Clear the invalid seat credentials |
| 403 | `wrong_turn`, `local_only` | Wait for your turn or check the request address |
| 404 | `unknown_room` | Check the room code |
| 409 | `full`, `waiting`, `cannot_deal`, `stale_revision`, `paused`, `voting`, `vote_expired` | Refresh the lobby or snapshot |
| 422 | `illegal_action`, `bad_split` | Choose a legal action |
| 426 | `update_required`, `protocol_mismatch`, `rules_mismatch`, `engine_incompatible`, `feature_mismatch` | Use a compatible build. No seat or hand is returned. |
| 429 | `social_limit`, `chat_limit` | Pause requests or wait for space to free up |
| 503 | `engine_unavailable`, `view_unavailable`, `refresh_view`, `unavailable` | Reconnect and request the current state |

A write may have succeeded even if the connection dropped. Never retry a move automatically. If the engine fails to start when the last player joins, the final seat remains available.

After a lost `POST /v2/next` response or `503 refresh_view`, request `/view` using the existing seat token. Continue with the new hand if present. Only the host can request another deal, and only if the latest snapshot still shows an open pool and a finished deal. Use its current `rev` and `generation`. Replaying a successful deal request with the old revision and unchanged control generation returns `409 cannot_deal`.

For social operations, `400 invalid_peer` or `bad_message` requires input correction. `404 contact_unavailable` can mean an unknown or unavailable peer, an existing relationship or a block. Refresh contacts after `409 no_request`, `contact_changed` or `social_limit`. The latter means a contact limit, distinct from a rate limit (429).

## Go → Rust

The server creates a temporary directory under `TABLE_TMP` with a `.local-table` marker. Both `TABLE_TMP` and `TABLE_ENGINE` hold absolute paths. For each request, Go starts a `room` process in this working directory, writes JSON to stdin and reads JSON from stdout. The engine accepts up to 65536 input bytes. Go waits up to 4 seconds.

Go includes `engine` and `rules_version` on every command to Rust. The first is the server’s build pin. The second comes from the room after creation.

- `rules` resolves the requested `target` into the full Sochi preset before the first seat is allocated. Go checks the engine and edition and retains an immutable copy. If the adapter is unavailable, the room is never created.
- `new` starts the game with the pinned `rules`, full `names` list and `humans` count. Mixed tables add `ai_v1`, one level per bot after the human seats. Before admitting the last player to a profiled game, Go checks a fresh host projection for the correct seats and names. If startup cannot be confirmed, it frees the last seat and rotates the internal game and event identifiers.
- `table` retrieves one seat’s snapshot. Go checks `audited`, the full preset and both `seat` and `viewer` against the authorized seat before caching the snapshot.
- Before `act`, `next`, `online_round` or `online_end` the server clears all cached room snapshots. A normal acknowledgement contains `ok: true` and advances the revision by exactly one. The server rejects snapshots older than the last confirmed revision.

### Deal and score recovery

If `room` returns no bytes for `next` and time remains, Go retries the identical command once with the same token within the original four-second budget. An explicit rejection, malformed reply or expired deadline rules out a retry. If the reply is still missing, the server confirms the deal only after validating a fresh snapshot at the expected revision. Otherwise it returns `503 refresh_view`. Recovery cannot deal a second hand or change the previous score.

For a profiled table, the server rechecks an unconfirmed result even if all players close the app. When access expires, it revokes seat tokens and retains the internal data needed to verify the result. A natural game close counts exactly once for each profile. If writing `players-v1.json` fails, the server tries to record the before and after values in `pending-results-v1.json`. Replay after restart applies the already computed values. If both writes fail, the result exists only in memory. Restore write access to `TABLE_DATA` and wait for persistence before stopping the server.

HTTP clients cannot select arbitrary Rust commands or supply a path to the server’s data.

## Changing the contract

When changing the protocol, update this document, the handler tests and the client check. A breaking change requires a new versioned route and a client migration plan. When upgrading the engine, pin its tag in `engine.rev` and run the Docker build with integration tests. Add a `CHANGELOG.md` entry and update `VERSION` before tagging the server.
