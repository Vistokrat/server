# Installing and testing the Vistokrat server

**English** · [Русский](HOWTOINSTALL.ru.md)

Choose the setup that fits your task. Go alone is enough for the handler checks. To play a game, use Go with the Rust engine or a prebuilt container image. For a server-only setup, stop before the Client section.

### Upgrade and rollback

Use engine `v0.1.1+2` with [server `v0.3.0`](https://github.com/Vistokrat/server/releases/tag/v0.3.0). Online play needs a separate `0.1.16+33` lab APK with your server’s public certificate. Before upgrading, wait for the results of all finished games to reach the profiles. If the server reports a write failure, check access to `TABLE_DATA` and wait for the retry to succeed.

1. Finish active games, stop only this server and back up the entire private `TABLE_DATA` directory together. Include `players-v1.json`, `pending-results-v1.json` and `contacts-v1.json` when present. Keep the Compose project name and identity volume. Do not copy private keys into the source tree.
2. Start the new server first. Verify `table version` and join with both local builds `0.1.15+32` and `0.1.16+33` using the same public root and each client's own `engine.rev`. Check the old profile before changing settings. Use a separate test device if the signing identity differs.
3. To roll back, stop the server, preserve its data separately and use a separate checkout of server `v0.2.1` with engine `v0.1.1+2`, lab client `0.1.15+32` and a copy of the pre-upgrade data. Keep the matching certificate. The older server has no social features and rejects `0.1.16`. Later changes are absent from the old snapshot. Neither rooms nor messages survive a restart.

## 1. Standalone checks

Start in an empty directory. Skip cloning if you already have `server/` at tag `v0.3.0`. For a prebuilt image, go straight to the [Docker instructions](LINUX.md) after cloning.

```bash
git clone --branch v0.3.0 --depth 1 https://github.com/Vistokrat/server.git server
cd server
go version
go run ./cmd/table version
go vet ./...
go build ./cmd/table
go test -count=1 -v -timeout 30s -run '^(TestPauseMajority|TestStandaloneAdmissionRejectsMissingEngine)$' ./...
cd ..
```

CI uses Go 1.27.5. Both tests should report `PASS`. The second starts a local HTTP server on an ephemeral port and verifies that a missing engine blocks room creation before registration. Integration tests use the real `room` executable and also check that the final seat remains free if the engine disappears between creation and admission.

For the isolated compatibility check, install the Dart SDK on PATH and place the matching `mobile/` next to `server/`. Keep `127.0.0.1:18655` free. This command starts its own temporary HTTPS listener and runs the real Dart transport against incompatible versions, a malformed response and valid requests. It refuses to use an occupied port.

```bash
(cd server && go run ./checks/preflight)
```

## 2. Docker on Linux x86_64

You need Git, Docker Engine 28 or later with Compose v2 and `--wait` support, Python 3 and a free port 18655. Run these commands from the parent directory containing `server/`. The first build needs access to base images, Debian packages and Cargo dependencies.

```bash
git clone --branch "$(cat server/engine.rev)" --depth 1 https://github.com/Vistokrat/engine.git engine
docker compose -p vistokrat -f server/compose.yaml build table
docker compose -p vistokrat -f server/compose.yaml up -d --no-build --pull never --wait
docker compose -p vistokrat -f server/compose.yaml ps -a
docker compose -p vistokrat -f server/compose.yaml exec -T table /usr/local/bin/table version
python3 server/lab_check.py --project vistokrat
```

The build runs `go vet` and the full Linux test suite with the Rust engine. The `identity` process creates the certificate once and exits normally with code 0. The `table` and `gateway` services stay up. Look for `127.0.0.1:18655`, `table_network: none` and confirmation that the checks rejected an incorrect certificate and a request without a session.

If you already cloned the engine, compare `git -C engine describe --tags --exact-match` with `server/engine.rev` and inspect `git -C engine status --short`. Use a separate working copy to build a different version. Before compilation, Docker and `run.ps1` check the Rust package name and version against the expected values. This check does not verify the commit ID or whether the working tree is clean.

### Prebuilt image

Download `vistokrat-linux-amd64.tar.gz` and `SHA256SUMS` from [release `v0.3.0`](https://github.com/Vistokrat/server/releases/tag/v0.3.0) into an `image/` directory alongside `server/`. If using the manual build artifact `vistokrat-server-linux-amd64`, extract it there and compare `image/server.commit` with `git -C server rev-parse HEAD`. Skip the engine clone and `build` steps. Verify and load the image.

```bash
(cd image && sha256sum -c SHA256SUMS && docker image load -i vistokrat-linux-amd64.tar.gz)
```

Continue with `up` above and run `lab_check.py`. The project name `-p vistokrat` selects the image tag `vistokrat-table:local` and keeps the certificate and profile volumes across restarts.

### Logs and shutdown

```bash
docker compose -p vistokrat -f server/compose.yaml logs --tail 60 table gateway
docker compose -p vistokrat -f server/compose.yaml down
```

A normal `down` preserves the certificate and the profile volume at `/players`. Removing volumes with `-v` deletes profiles, statistics, relationships and blocks and requires rebuilding clients with a new certificate. Back up the entire private directory only with the table stopped. Chat lives in memory and expires within 24 hours. Removal, blocking or server restart clears it sooner. HTTPS protects transmission. The server sees the text and there is no end-to-end encryption.

## 3. Windows x64 without Docker

Install PowerShell 7, Git, Rust with the MSVC toolchain and Visual Studio Build Tools with C++ support. Run the commands from the parent directory. This setup stores a local Go installation and server data under `..\.runtime\pref-go`. Use a writable directory and give concurrent server instances separate data directories.

```powershell
$tag = (Get-Content .\server\engine.rev -Raw).Trim()
git clone --branch $tag --depth 1 https://github.com/Vistokrat/engine.git engine
cargo fetch --manifest-path .\engine\Cargo.toml --locked
pwsh -NoProfile -File .\server\install.ps1
pwsh -NoProfile -File .\server\run.ps1 -Mode test
pwsh -NoProfile -File .\server\run.ps1 -Mode serve
```

Skip cloning if the required engine is already available. Run `install.ps1` once to download a local copy of Go and verify its SHA-256 checksum. Skip that step if `..\.runtime\pref-go\go\bin\go.exe` exists. The `run.ps1` script uses the local compiler and runs Cargo offline. If Cargo cannot find dependencies, run `cargo fetch` again with network access.

In `serve` mode, logs appear in the terminal. To stop the server, open another PowerShell window and create an empty file at the path printed on startup. Replace the placeholder in `New-Item -ItemType File -Path '<путь из сообщения To stop it>'` with the path from the “To stop it” message. Wait for the process to exit. An abnormal shutdown may leave a temporary database under `..\.runtime\pref-go\sessions`. The `serve` script stores `players-v1.json` in `..\.runtime\pref-go\players`. Set `TABLE_DATA` to a separate absolute directory for each standalone process. Without this setting the standalone process keeps profiles in memory only.

## 4. Client

The [public APK `0.1.16+33`](https://github.com/Vistokrat/mobile/releases/tag/v0.1.16%2B33) supports offline play and automatically checks GitHub for updates. You confirm installation in the Android system installer. The APK contains no local server CA. For Play online, build a separate lab APK. From the parent directory, clone any missing source repositories. Skip each checkout you already have.

```bash
git clone --branch v0.1.16+33 --depth 1 https://github.com/Vistokrat/mobile.git mobile
git clone --branch v0.1.1+2 --depth 1 https://github.com/Vistokrat/engine.git engine
python3 -B mobile/tool/build_local.py --check-only --tag v0.1.16+33
```

The Dart scripts read the app version from the adjacent `mobile/pubspec.yaml` and simulate engine and rules identifiers. Use `0.1.16+33` to check the new routes. A client reporting engine `0.1.0` gets a nonblocking update recommendation. An unsupported rules edition or a `/v1` request must leave the seat free.

This section covers mobile protocol checks and play on a phone. Place a compatible `mobile/` checkout alongside the server as described in the [ICD](ICD.md). The Dart checks in `server/checks/` import `../../mobile/lib/online_api.dart`. APK builds require Python 3.11 or later and the tools listed in the client instructions. Both build paths invoke `mobile/tool/build_local.py`, which reads the version and build number from `mobile/pubspec.yaml`. On Windows, the optional `-BuildNumber` argument overrides the number for this test build only.

- **Docker.** With the Dart SDK installed, run `python3 server/lab_check.py --project vistokrat --dart` against a fresh server. Run `python3 server/lab_check.py --project vistokrat --apk` to build APKs with the Docker server’s public certificate. Find them in `mobile/build/local-apks/`.
- **Windows without Docker.** Run `pwsh -NoProfile -File .\server\build-client.ps1`. The APKs appear in `..\.runtime\pref-online\build`. While the Windows server is running, you can check the client separately.

```powershell
$root = (Get-Content ..\.runtime\pref-go\online-public.json -Raw | ConvertFrom-Json).PREF_ONLINE_ROOT
dart "-DPREF_ONLINE_ROOT=$root" server/checks/check_client.dart
dart "-DPREF_ONLINE_ROOT=$root" server/checks/check_contacts.dart
```

For Docker, run the same contact test from the parent directory with the public test root from the running table. Use disposable profiles. It checks three players, contact consent, blocked access, message retries, receipts, and filling a six-seat room with four bots.

```bash
root=$(docker compose -p vistokrat -f server/compose.yaml exec -T table /usr/local/bin/table public | python3 -c 'import json,sys; print(json.load(sys.stdin)["PREF_ONLINE_ROOT"])')
dart "-DPREF_ONLINE_ROOT=$root" server/checks/check_contacts.dart
```

Windows and Docker use different certificates. Rebuild the client when you change hosts or root certificates. Never transfer the private key or identity file. On Windows, DPAPI protects the private key under the current user account.

Install the APK matching each test device’s architecture. Replace the serial number below with one from `adb devices` and supply the path to your APK.

```bash
adb -s emulator-5586 install -r /path/to/app-local-x86_64-release.apk
adb -s emulator-5586 reverse tcp:18655 tcp:18655
```

In the app, select **Играть онлайн** (Play online). Create a room on one device and enter all six digits of its code on the others. Before stopping the server, remove the port mapping on each device with `adb -s emulator-5586 reverse --remove tcp:18655`.

## 5. Manual build on GitHub

To build the image, select `Actions → Server → Run workflow` and choose the default branch. The job checks out the public `engine` repository in the same organization at the tag from `engine.rev`. No separate access token is required.

Pull requests and manual runs on the default branch check the previous client `v0.1.15+32`, the shared engine `v0.1.1+2` and the server build. Go tests run the real `room` process. The Dart client checks rejection of an untrusted CA, games with 2–6 seats and seat recovery. Only a manual run on the default branch exports the image. For friends and chat, use client `0.1.16+33` from section 4.

The build stops if the tag is unavailable or the package version does not match. On success, GitHub keeps the image archive, checksum, versions and both commit IDs for three days. Registry publishing and automatic deployment are disabled.
