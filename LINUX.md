# Vistokrat on Android with a local Docker server

**English** · [Русский](LINUX.ru.md)

Server `v0.3.0` with engine `v0.1.1+2` hosts test games of Sochi for 2–6 people. Connect all devices by ADB to the computer running Docker. Six-digit room codes work on this server. Friends connecting over the internet cannot reach it.

For Play online, build a [separate `0.1.16+33` lab APK](HOWTOINSTALL.md#4-client) with your server’s public certificate. The public APK supports offline play and automatically checks GitHub for updates. You confirm installation in the Android system installer. It contains no local server CA.

## First start on Linux x86_64

You need Git, Docker Engine 28 or later with Linux containers and Compose v2 with `--wait` support, Python 3 and a free port 18655. Read the [upgrade and rollback instructions](HOWTOINSTALL.md#upgrade-and-rollback) before replacing the server.

Download `vistokrat-linux-amd64.tar.gz` and `SHA256SUMS` from [release `v0.3.0`](https://github.com/Vistokrat/server/releases/tag/v0.3.0) into an `image/` directory. Run these commands from its parent directory. Skip cloning if `server/` already contains that tag. Stop if checksum verification fails.

```bash
git clone --branch v0.3.0 --depth 1 https://github.com/Vistokrat/server.git server
(cd image && sha256sum -c SHA256SUMS && docker image load -i vistokrat-linux-amd64.tar.gz)
docker compose -p vistokrat -f server/compose.yaml up -d --no-build --pull never --wait
docker compose -p vistokrat -f server/compose.yaml exec -T table /usr/local/bin/table version
python3 server/lab_check.py --project vistokrat
```

Check for server version `0.3.0`, `127.0.0.1:18655`, `table_network: none`, `gateway_socket_filter: true` and TLS 1.3. The `identity` service exits with code 0 after setup. The project name `vistokrat` selects the image `vistokrat-table:local` and the certificate and profile volumes. For the legacy `Preferans-Linux-Docker.zip` archive, follow its own instructions and use its original project name `preferans-855e-qa`. Changing the project name selects different volumes.

## Restart in Docker Desktop

Use Linux container mode. Open PowerShell in the parent directory of `server/`. You only need to load the image once.

```powershell
docker compose -p vistokrat -f server/compose.yaml up -d --no-build --pull never --wait
python -B server/lab_check.py --project vistokrat
docker compose -p vistokrat -f server/compose.yaml exec -T table /usr/local/bin/table version
```

Server `0.3.0` accepts clients `0.1.16+33` and `0.1.15` for protocol 2 and rules 1. Use `0.1.16+33` for the new features. An older APK can trust the same certificate and still be refused with `update_required`. If the app version or the certificate changed, build a matching local client with `python -B server/lab_check.py --project vistokrat --apk`. Install the x86_64 or ARM64 split from `mobile/build/local-apks/` for the device. Keep the existing app and its saves if the signing identity differs.

If the server from `server/run.ps1` is using the port, shut down your instance normally first. To run directly on Windows without Docker, use `pwsh -NoProfile -File .\server\run.ps1 -Mode serve`. The Windows server has its own certificate.

## Connect Android devices

1. On a new host, build the app with that host’s certificate as described below. An APK from the original computer will reject a server with a different trust root.
2. Install the matching APK on each test device. Authorize USB debugging only on a trusted computer. Replace `emulator-5586` with the serial number from `adb devices`. Run the following command separately for each device.

   ```bash
   adb -s emulator-5586 reverse tcp:18655 tcp:18655
   ```

3. In the app, select **Играть онлайн** (Play online) → **Создать комнату** (Create room). For a short game, choose 6 seats and a pool target of 1. Tap **Открыть стол** (Open table). On the other devices, tap **Войти по коду** (Join by code) and enter all six digits.
4. Play starts when the last player joins. With six seats, three players receive cards each deal. After scoring, the host starts a new deal. If the port mapping drops, repeat the ADB command and return to the table while the server still holds the room.

A private host with a profile can tap **Start with bots** before all guests arrive. If another guest joins at that moment, review the updated lobby. In matchmaking, bots can fill vacancies only after all selected players opt in and wait at least 15 seconds. The bot names persist during reconnect.

In **Friends**, send a request by ID or tap a human player at the table. After acceptance, check a message and unread count. Status sharing is opt-in. Blocking or removing a friend deletes the chat for both. The server can read the text over HTTPS. There is no end-to-end encryption. Use only test messages. See [the API](ICD.md#friends-and-messages).

## Rejoin a game

If the app crashes, reopen it on the same device and tap **Вернуться за стол** (Return to table). You do not need to enter the code again. Restore the ADB port mapping if necessary. The app shows your seat, current hand and remaining pause or vote time. It requests current state from the server without resending the previous move.

If the reply to Next deal is lost, check the table first. If you see a new hand, continue playing. Ask for the next deal again only if the server still shows a finished deal in an open pool. Recovery preserves the seats and previous score. A finished game counts only once.

The device keeps seat credentials in an encrypted file. To take a break, use the back arrow. Confirming **Покинуть стол** (Leave table) removes the saved seat token. A device with the original profile key can recover the active seat. A room code alone cannot reclaim another player’s seat. Start a new game if the server stops, you clear the app’s data or the room expires. A profiled room expires after four hours without table activity. Reading the lobby or a hand does not extend it. A completed room expires after 15 minutes.

## Voting

Open **Меню стола** (Table menu) in the upper right. The proposer’s vote counts automatically. All humans, including players waiting for their turn to participate, have 30 seconds to vote. Bots have no vote. If the proposal falls short, play resumes at the same decision. After two consecutive unsuccessful proposals by the same participant on the same turn, that player must wait for a game action or 30 seconds before proposing again.

- **Pause for 90 seconds.** A proposal needs more than half of all votes. Six humans need four votes, three need two. A solo human can pause immediately. Each player can take one approved pause per game. Voting on another player’s pause, a rejection or an expired vote does not use this allowance. Play resumes automatically.
- **End the deal.** At private tables without bots, between tricks, the player on turn can propose how to divide the remaining tricks. The **Все** (All) button gives the selected player all remaining tricks. Players keep any tricks already won. With unanimous approval, Rust scores the deal under the usual rules. The host can then start the next deal.
- **End the game.** Any participant can propose settling the game immediately. The vote must be unanimous. The unfinished deal earns no points or penalties. If no deal has yet been completed, the final score is zero. Early termination does not affect profile statistics.

## New host or certificate

On first startup, Docker creates a local test certificate valid for three months. The server’s private key stays in the `vistokrat_identity` Docker volume. The app receives only the public root certificate. Client checks are in `server/checks/`. Building APKs requires the full project with Flutter, the Android SDK, dependencies and Rust libraries for both architectures ready.

If the server is running from the full project on the build machine, run this command from the project root.

```bash
python3 server/lab_check.py --project vistokrat --apk
```

If the server and build run on different computers, export the public certificate from the running project on Linux.

```bash
docker compose -p vistokrat -f server/compose.yaml exec -T table /usr/local/bin/table public > online-public.json
```

Transfer only this JSON file over a trusted channel to the parent directory containing `mobile/` and `engine/`. From that directory, start the build with Python 3.11 or later. The version and build number come from `mobile/pubspec.yaml`.

```bash
python3 mobile/tool/build_local.py --config online-public.json
```

Find the APKs in `mobile/build/local-apks/`. Startup stops if the certificate expires or the volume is damaged. To use a fresh certificate while retaining the previous volume, choose a new project name in every command, build the image from source under that name and rebuild the APKs.

## Build the server from source and repeat the tests

The build needs access to base images, Debian packages and Cargo dependencies. Run these commands from the parent directory containing `server/` and `engine/`.

```bash
docker compose -p vistokrat -f server/compose.yaml build table
docker compose -p vistokrat -f server/compose.yaml up -d --no-build --pull never --wait
python3 server/lab_check.py --project vistokrat --dart
```

The `--dart` check requires the Dart SDK on PATH. It creates test rooms, so use a fresh server with no other players’ games. It checks rejection of an untrusted root certificate, seven join attempts for six seats, out-of-turn play and repeated actions. It also plays ten tricks and verifies the shared score at every table size. Running without `--dart` creates no rooms.

Before starting a server, run `go run ./checks/preflight` in `server/` with Dart on PATH and port 18655 free. With a fresh table running, the next commands test contacts and filling vacant seats, then voting with six clients. Use a disposable player database.

```bash
root=$(docker compose -p vistokrat -f server/compose.yaml exec -T table /usr/local/bin/table public | python3 -c 'import json,sys; print(json.load(sys.stdin)["PREF_ONLINE_ROOT"])')
dart "-DPREF_ONLINE_ROOT=$root" server/checks/check_contacts.dart
dart "-DPREF_ONLINE_ROOT=$root" server/checks/check_pause.dart
```

The following optional scripts are only available in the separate Android QA workspace. For automated UI testing in the full Windows project, install Python with Pillow, the Android SDK and the emulator, and prepare an Android system image. In the first terminal, start at the project root, set `$env:PREF_QA_GPU='swiftshader'` for software rendering and run `python -B android-qa/online_six/devices.py start --boot-jobs 1`. Leave this terminal open. In a second terminal, replace the placeholder in `$run` with the ID from the first terminal and specify the APK built for the current certificate.

```powershell
$run = 'идентификатор-из-первого-окна'
$apk = 'mobile/build/local-apks/app-local-x86_64-release.apk'
$env:PREF_QA_CAPTURE = 'votes'
try {
  python -B android-qa/online_six/devices_app.py $run $apk
  if ($LASTEXITCODE) { throw 'Установка не удалась' }
  python -B android-qa/online_six/vote_round.py $run vistokrat $apk
  if ($LASTEXITCODE) { throw 'Партия не прошла проверку' }
} finally {
  python -B android-qa/online_six/devices.py stop $run
}
```

## Isolation and shutdown

Go manages rooms. Rust validates moves and scores deals. The containers run as UID 65532 with no additional privileges, a read-only filesystem and explicit volumes. The `identity` and `table` containers have networking disabled. The server opens a Unix socket for TLS. The gateway forwards encrypted bytes without access to the private key or game databases. The host publishes the port only at `127.0.0.1:18655`. After opening its listening socket, the gateway process applies an additional seccomp filter to all threads. Before accepting clients, it checks that creating IPv4 and IPv6 sockets for TCP and UDP is blocked. This check covers the running gateway process. The Docker administrator retains control of the host and containers.

After manual play, remove the port mapping from each device you used and stop only this project.

```bash
adb -s emulator-5586 reverse --remove tcp:18655
docker compose -p vistokrat -f server/compose.yaml down
```

Stopping the table removes rooms and their temporary databases. In-person scoring, offline bot games and Bluetooth games work independently. A normal `down` preserves the certificate and profile volumes. Removing volumes with `down -v` deletes player statistics and requires rebuilding the APKs for a new certificate.

`TABLE_DATA=/players` stores profiles, statistics, pending results and `contacts-v1.json` for relationships, blocks and visibility settings. Stop the table before backing up these files together. Presence and chat live in memory only. Restarting clears them. Messages expire within 24 hours even if the server stays up.
