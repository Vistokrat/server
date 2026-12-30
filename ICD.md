# Vistokrat server interface control document (ICD)

**English** · [Русский](ICD.ru.md)

Server `0.2.1` uses HTTPS endpoints under `/v2`. Build it with `engine v0.1.1+2` from [engine.rev](engine.rev). Install client `0.1.15` before connecting. Finish any active games before replacing the server. Stopping it ends its temporary rooms.

Android builds `0.1.15+31` and `0.1.15+32` share the online identifier `0.1.1`. Every private Go → Rust command carries `engine` set to `0.1.1+2`. A build suffix in `X-Vistokrat-Engine` is rejected before seat allocation.

## Mobile client → Go

The base URL is `https://127.0.0.1:18655/v2`. The client trusts the public root certificate for its local server. Use TLS 1.3, POST, one `Content-Type: application/json` header and a single UTF-8 JSON object of at most 2048 bytes. The server rejects query parameters, unknown fields, a different Host or an Origin header. JSON responses carry `Cache-Control: no-store`.

### Compatibility on every request

Supply each version header exactly once. The server checks them before allocating a seat, recovering a lost response, reading a cached hand or applying a move. These declarations describe compatibility. They cannot prove the identity or integrity of the client.

| Header | Request | Successful response |
| --- | --- | --- |
| `X-Vistokrat-App` | `0.1.15` without build number or local suffix | Omitted |
| `X-Vistokrat-Engine` | `0.1.0` or `0.1.1` | `0.1.1` |
| `X-Vistokrat-Protocol` | `2` | `2` |
| `X-Vistokrat-Rules` | `1` | The room’s pinned edition, currently `1` |
| `X-Vistokrat-Update` | Omitted | `recommended` for client engine `0.1.0`, otherwise `current` |

Both permitted engines can play together. A missing, repeated or incompatible version header fails with HTTP 426. Older `/v1` clients must upgrade. Do not retry with invented versions. An update recommendation never blocks play.

### Operations

Admission returns `room` (six digits), `seat` (a zero-based index) and `token`. Seat operations require one `Authorization: Bearer <token>` header. Do not log this header, device secrets, invitations, request IDs or private snapshots.

| Path after `/v2` | Body | Result |
| --- | --- | --- |
| `/create` | `seats` 2–6, optional `target` 1–100 (default 20), `request`, optional `profileKey` and `bots` array | Host takes seat 0. Bots require a profile. |
| `/join` | `request` and either `room` or `invite`, with `profileKey` for profiled tables | The last human starts a Sochi game |
| `/lobby` | `{}` | `room, seat, seats, target, members, names` |
| `/leave` | `{}` | Only the host can close an unfilled room. All seat credentials are revoked |
| `/view` | `{}` | `ok, rev, state, control` for the caller’s seat |
| `/act` | `rev, generation, id` | An action available to the current player |
| `/next` | `rev, generation` | Only the host can advance after a completed deal |
| `/propose` | `rev, generation, kind` and, for `round`, `tricks` | A `pause`, `round` or `end` proposal |
| `/vote` | `rev, id, yes` | A vote on the proposal identified by `id`. The `yes` field is a Boolean |

For room admission, the client generates a `request` ID of 32 lowercase hexadecimal characters. This ID is mandatory for matching and cancellation. Without it, anonymous admission cannot be recovered. Retry the same attempt with the original ID and exact set of fields. Changing the parameters under the same ID returns `409 request_conflict`. A room code alone cannot reclaim a seat. To reconnect with a stored token, request `/lobby` and, once play starts, `/view`.

Before sending an admission, Android stores the request and its parameters in the protected seat file. After a validated reply the seat replaces the request atomically. After a restart the player can retry the same request or explicitly discard it. No moves are stored for replay.

The client separates seats, online identities and searches by local player ID. Only the original `main` player can recover an older installation-wide record. On shared devices that player must confirm the transfer. Switching local players is not authentication. If the protected file is full, a new reservation fails without erasing any existing one.

The engine owns `rev`. Voting and pause state use `control.generation`. Players cannot move while a vote or pause is active. The `control` object includes `used` for the caller’s seat, `pausedMs` and `vote`. During a vote, `vote` contains `id, kind, by, yes, no, needed, mine, leftMs` and, when allocating tricks, `tricks`. See the [voting rules](LINUX.md#voting).

Send the current integer `generation` on every `/act`, `/next` and `/propose`. Legacy clients may omit it on `/act` and `/next` only. Omission there means zero, so a later generation returns `409 stale_revision`. A missing generation on `/propose` always returns `409 stale_revision`. Explicit `null` on any of these routes returns `400 invalid_json`. A move resets proposal cooldowns for the new position.

Send both distinct cards in a single discard action, `discard:<первая>:<вторая>`. Replace the two placeholders with the first and second card IDs. A `claim` action requires a `round` vote. Supply the final trick counts for every seat in `tricks`. The counts must sum to 10 and preserve all tricks already won. Action responses contain `ok` and `rev`. Request `/view` again to obtain an updated snapshot.

### Profiles, invitations and matchmaking

Use a fresh device secret `profileKey` of 64 random lowercase hexadecimal characters. The server stores its digest and returns a public 12-character ID. Anyone with the key can recover the seat and rename the player. Keep it in protected storage. A nickname or ID cannot authenticate a player.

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

Matchmaking uses a target of 10 and equal seat counts. Each pair must fit a 100-point window that grows by 20 per second of their shorter wait, capped at 140 seconds. Poll within 45 seconds to retain the queue entry. After 15 seconds, vacant seats can go to adaptive bots only if each selected human opted in and waited the full delay. Code entry is closed for matched tables. Only humans vote. Trick allocation by vote requires a private table with no bots.

Profile rooms expire after four hours without table activity. Reading the lobby or a hand and restoring an existing admission do not extend that time. A new seat, invitation operation, move or valid vote counts as activity. Finished tables retain their results for 15 minutes. A guest who goes back to the menu keeps the seat. The waiting host can close the room. Starting another game while someone is absent requires the existing table to end or expire.

Run [checks/check_players.dart](checks/check_players.dart) against a dedicated local test server with its public root passed as `PREF_ONLINE_ROOT` to Dart. It creates temporary players, checks six seats and the rejected seventh, tests admission recovery, queues and cancellation, and plays a mixed game to completion. Use a disposable player database.

## Errors and retries

Error responses have a single `error` field, for example `{"error":"wrong_turn"}`. Check the HTTP status first.

| Status | Example | Recovery |
| --- | --- | --- |
| 400 | `invalid_json`, `bad_capacity`, `bad_target` | Correct the request |
| 401 | `invalid_session` | Clear the invalid seat credentials |
| 403 | `wrong_turn`, `local_only` | Wait for your turn or check the request address |
| 404 | `unknown_room` | Check the room code |
| 409 | `full`, `waiting`, `stale_revision`, `paused`, `voting`, `vote_expired` | Refresh the lobby or snapshot |
| 422 | `illegal_action`, `bad_split` | Choose a legal action |
| 426 | `update_required`, `protocol_mismatch`, `rules_mismatch`, `engine_incompatible` | Use a compatible build. No seat or hand is returned. |
| 503 | `engine_unavailable`, `view_unavailable`, `refresh_view` | Reconnect and request the current state |

A write may have succeeded even if the connection dropped. Never retry a move automatically. If the engine fails to start when the last player joins, the final seat remains available.

## Go → Rust

The server creates a temporary directory under `TABLE_TMP` with a `.local-table` marker. Both `TABLE_TMP` and `TABLE_ENGINE` hold absolute paths. For each request, Go starts a `room` process in this working directory, writes JSON to stdin and reads JSON from stdout. The engine accepts up to 65536 input bytes. Go waits up to 4 seconds.

Go includes `engine` and `rules_version` on every command to Rust. The first is the server’s build pin. The second comes from the room after creation.

- `rules` resolves the requested `target` into the full Sochi preset before the first seat is allocated. Go checks the engine and edition and retains an immutable copy. If the adapter is unavailable, the room is never created.
- `new` starts the game with the pinned `rules`, full `names` list and `humans` count. Mixed tables add `ai_v1`, one level per bot after the human seats. Before admitting the last player to a profiled game, Go checks a fresh host projection for the correct seats and names. If startup cannot be confirmed, it frees the last seat and rotates the internal game and event identifiers.
- `table` retrieves one seat’s snapshot. Go checks `audited`, the full preset and both `seat` and `viewer` against the authorized seat before caching the snapshot.
- `act`, `next`, `online_round` and `online_end` change the state. They require `ok: true` and a revision increase of exactly one. Before attempting a write, the server clears all cached snapshots for the room.

HTTP clients cannot select arbitrary Rust commands or supply a path to the server’s data.

## Changing the contract

When changing the protocol, update this document, the handler tests and the client check. A breaking change requires a new versioned route and a client migration plan. When upgrading the engine, pin its tag in `engine.rev` and run the Docker build with integration tests. Add a `CHANGELOG.md` entry and update `VERSION` before tagging the server.
