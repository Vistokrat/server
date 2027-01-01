# Vistokrat server changelog

**English** · [Русский](CHANGELOG.ru.md)

## 0.3.0

- Accept mobile `0.1.16+33` and previous `0.1.15` clients for play. Keep protocol 2, Sochi rules 1 and engine `0.1.1+2`. Expose the release and feature versions via `table version` and anonymous `POST /v2/status`.
- Let a profiled private host fill open seats with bots. Recheck the lobby before starting. Keep the 15-second opt-in delay for automatic matchmaking. Label bots with names from a fixed list.
- Add mutual friends, blocking and optional presence. Validate schema 1 of `contacts-v1.json` before loading. Persist relationships and consent when `TABLE_DATA` is set.
- Add friend-only messages with unread counts and retry protection. The server sees plaintext and keeps it in memory for up to 24 hours. Removal, blocking or restarting clears the conversation.
- Recover a lost `next` reply by checking the new deal against a fresh table snapshot. Return `503 refresh_view` if the result is uncertain. Recovery preserves the previous deal’s score and counts the final game result only once per profile.
- Exercise previous client `0.1.15+32` against the running image with engine `v0.1.1+2` in CI. The Linux x86_64 Docker image is available as `vistokrat-linux-amd64.tar.gz` in [release `v0.3.0`](https://github.com/Vistokrat/server/releases/tag/v0.3.0).

## 0.2.1

- Pass the exact `0.1.1+2` build to Rust and keep `0.1.1` in HTTPS headers. Client `0.1.15+31` can still join and reconnect.
- Check the previous client against its own engine, then exercise the new server image in CI. Refresh the Rust builder image.
- Report the tool name and result on subprocess failures and timeouts without printing command arguments.

## 0.2.0

- Require `X-Vistokrat-App: 0.1.15` on every request.
- Prefer a waiting player over a bot when filling a match.
- Retry pending rating updates after a storage failure without counting the same game twice.
- Require version headers on `/v2`, including retries and restored sessions. Requests to `/v1` now require a client update.
- Accept mobile engines `0.1.0` and `0.1.1` together under protocol `2` and rules edition `1`. The host runs `engine v0.1.1`.
- Pin the complete preset at creation, then verify every fresh seat projection against it. Stopping the server still closes rooms.

## 0.1.0

This is the first independent server release. Earlier APK versions refer to the client.

- Local Sochi rooms for 2–6 seats, seat recovery and voting.
- Move validation and scoring through `engine v0.1.0`. The [ICD](ICD.md) describes the interface.
- Docker and Windows scripts, plus test client `0.1.12-local+22`.
- A standalone test for rejecting admission when the engine is unavailable, and a manual image build that runs the full test suite.
