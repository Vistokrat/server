![Vistokrat server](docs/cover.svg)

# Vistokrat server

**English** · [Русский](README.ru.md) &nbsp; / &nbsp; [`v0.3.0`](https://github.com/Vistokrat/server/releases/tag/v0.3.0) · [Workspace](https://github.com/Vistokrat/workspace) · [Checks](.github/workflows/server.yml)

The Go server hosts local Sochi rooms for 2–6 players, verifies seat ownership and manages votes. The separate Rust engine handles game rules, bots and scoring. You can run the server without Android or Flutter. Version `0.3.0` adds private messages, optional presence and a host action to fill empty seats with bots.

[Installation and commands](HOWTOINSTALL.md) · [Interfaces and compatibility](ICD.md) · [Docker and Android play](LINUX.md) · [Changelog](CHANGELOG.md)

## Getting started

| Task | Requirements |
| --- | --- |
| Test the server on its own | Go 1.27 and the [standalone checks](HOWTOINSTALL.md#1-standalone-checks) |
| Start a table | A prebuilt image, or sibling `server/` and `engine/` directories for a source build |
| Connect an Android device | A test APK built with this server’s public certificate, ADB and port `127.0.0.1:18655` |
| Test the actual Dart client | The Dart SDK and a `mobile/` checkout alongside the server |

## Playing a game

For online play, build a [separate lab APK](HOWTOINSTALL.md#4-client) of `0.1.16+33` with your server’s public test certificate. Lab client `0.1.15+32` can still join, play and reconnect. Friends, chat, presence and host-initiated bot filling require `0.1.16`.

The [public APK](https://github.com/Vistokrat/mobile/releases/tag/v0.1.16%2B33) supports offline play. It checks GitHub for updates automatically. You confirm installation in the Android system installer. This APK contains no local server CA.

The server checks [protocol 2 and rules edition 1](ICD.md#compatibility-on-every-request) on each request and pins the preset and pool target for the whole game. Clients with wire engines `0.1.1` and `0.1.0` may play together. The latter gets an optional update recommendation.

In the Android test build, tap **Играть онлайн** (Play online). On one device, select **Создать комнату** (Create room), set the number of seats and the pool target, then tap **Открыть стол** (Open table). On the other devices, select **Войти по коду** (Join by code) and enter all six digits shown on the first device, including any leading zeros. Play starts when everyone joins. The host starts the next deal. At a six-seat table, three players receive cards each deal and the active seats rotate. At a private table with profiles, the host can tap **Start with bots** before the last guest joins. Bot names come from a fixed list, carry a bot label and stay the same on reconnect.

If the app crashes, reopen it on the same device and tap **Вернуться за стол** (Return to table). Android stores the seat credentials in an encrypted file excluded from backups. Android Keystore holds the key. The server keeps the hand and game log. A profile can recover its active seat on the same server after a lost response. Uninstalling the app, closing the room or stopping the server ends this recovery. The room code alone cannot reclaim an assigned seat.

If the reply to a new deal is lost, return to the table and check the hand first. The server verifies the deal with the engine and counts a completed game only once in each profile, even during recovery.

Players can vote to pause or end play. Only private tables without bots can allocate remaining tricks by vote. See [Voting](LINUX.md#voting).

## Friends and privacy

Open **Friends → Add by ID** or tap another player’s name at the table. The recipient must accept the request before either player can send messages. **Share my status** starts off. Only friends can see your status and approximate last visit if you enable it. Blocking also prevents new requests. It does not conceal the public profile at a shared table.

Only use test conversations. HTTPS protects messages in transit. **The server can read them. There is no end-to-end encryption.** Messages remain in server memory for up to 24 hours, with at most 50 per pair. A server restart, removal or block clears the conversation for both players. See [retention and permissions](ICD.md#friends-and-messages).

## Limits of this setup

The server listens locally. Invitations and room codes work on their issuing server only. Players see their opponents’ nicknames, IDs and statistics. Invite friends with a single-use link or search for opponents of similar strength. In matchmaking, bots can fill vacancies only after all selected players opt in and wait at least 15 seconds. See the [API](ICD.md).

The server holds up to 16 rooms. Inactive rooms expire after 4 hours and completed rooms after 15 minutes. A normal shutdown removes temporary games. Profile statistics persist separately in `TABLE_DATA`. Random human games, private human games and games with bots each have their own rating and counters. Ending by vote changes none of them. With `TABLE_DATA` set, the same private directory holds relationships, blocks and the choice to share status.

## Where to make changes

- [cmd/table/](cmd/table/) contains the Go program and its tests. `main.go` manages rooms, seat authorization, snapshots and calls to `room`. `votes.go` and `majority.go` handle voting. Change game rules in `engine`. See `profiles.go` for storage and settlement, `admission.go` for invitations and `match.go` for matchmaking. `contacts.go`, `messages.go` and `fill.go` handle the new operations.
- [revision.go](revision.go) embeds [VERSION](VERSION) and [engine.rev](engine.rev). Run `go run ./cmd/table version` from `server/` to see the release, engine, protocol, rules and feature versions. Build with `go build ./cmd/table`.
- Windows uses `cmd/table/localtls.go`, `run.ps1` and `scripts/identity.ps1`. The Linux files in `cmd/table/` and Compose provide process and network isolation.
- `lab_check.py` checks a running server. [checks/](checks/) contains the Dart client checks, APK build tests and a test that rejects a pause on a tied vote. With Go on your PATH, run `python -B -m unittest discover -v` from the server root. The package marker also lets the parent workspace discover these tests.

Add features alongside the relevant handler and its test. Extract a package when it isolates a distinct responsibility. For a new network action, update the [ICD](ICD.md) and test rejection in an invalid state.

## Releases

[Release `v0.3.0`](https://github.com/Vistokrat/server/releases/tag/v0.3.0) includes the Docker image `vistokrat-linux-amd64.tar.gz` with engine `v0.1.1+2`. Use `compose.yaml` from the same tag. Read [upgrade and rollback](HOWTOINSTALL.md#upgrade-and-rollback) before replacing the server.

[GitHub Actions](.github/workflows/server.yml) runs standalone checks on pushes, pull requests and manual runs. Pull requests and manual runs on the default branch also test Go with the Rust engine and play games through Dart client `0.1.15+32`. A [manual build](HOWTOINSTALL.md#5-manual-build-on-github) produces the image archive.

## Updating documentation

Update both languages in the same commit. Keep commands identical and link to documents in the reader’s language. CI checks that the required pairs are present.

## License

Source code is licensed under the [GNU Affero General Public License v3.0](LICENSE) (`AGPL-3.0-only`).
