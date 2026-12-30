# Installing and testing the Vistokrat server

**English** · [Русский](HOWTOINSTALL.ru.md)

Choose the setup that fits your task. Go alone is enough for the handler checks. To play a game, use Go with the Rust engine or a prebuilt container image. For a server-only setup, stop before the Client section.

### Upgrade and rollback

Build server `v0.2.1` with engine `v0.1.1+2`. To roll back, use a separate checkout of server `v0.2.0` with engine `v0.1.1`. Complete active games before stopping the server. Rooms are temporary. Keep the Compose project name and certificate volume to retain client trust. To verify admission, build clients `v0.1.15+31` and `v0.1.15+32` against the same lab certificate. Use each client's own `engine.rev`. Public offline APKs contain no lab certificate.

## 1. Standalone checks

Clone the repository into an empty workspace. If you already have a local copy of the server, start at `cd server`.

```bash
git clone https://github.com/Vistokrat/server.git server
cd server
go version
go vet ./...
go build ./cmd/table
go test -count=1 -v -timeout 30s -run '^(TestPauseMajority|TestStandaloneAdmissionRejectsMissingEngine)$' ./...
cd ..
```

CI uses Go 1.27.5. Both tests should report `PASS`. The second starts a local HTTP server on an ephemeral port and verifies that a missing engine blocks room creation before registration. Integration tests use the real `room` executable and also check that the final seat remains free if the engine disappears between creation and admission.

## 2. Docker on Linux x86_64

You need Git, Docker Engine 28 or later with Compose v2 and `--wait` support, Python 3 and a free port 18655. Run these commands from the parent directory containing `server/`. The first build needs access to base images, Debian packages and Cargo dependencies.

```bash
git clone --branch "$(cat server/engine.rev)" --depth 1 https://github.com/Vistokrat/engine.git engine
docker compose -p vistokrat -f server/compose.yaml build table
docker compose -p vistokrat -f server/compose.yaml up -d --no-build --pull never --wait
docker compose -p vistokrat -f server/compose.yaml ps -a
python3 server/lab_check.py --project vistokrat
```

The build runs `go vet` and the full Linux test suite with the Rust engine. The `identity` process creates the certificate once and exits normally with code 0. The `table` and `gateway` services stay up. Look for `127.0.0.1:18655`, `table_network: none` and confirmation that the checks rejected an incorrect certificate and a request without a session.

If you already cloned the engine, compare `git -C engine describe --tags --exact-match` with `server/engine.rev` and inspect `git -C engine status --short`. Use a separate working copy to build a different version. Before compilation, Docker and `run.ps1` check the Rust package name and version against the expected values. This check does not verify the commit ID or whether the working tree is clean.

### Prebuilt image from GitHub Actions

If you have the `vistokrat-server-linux-amd64` artifact, extract it into an `image/` directory alongside `server/`. Compare `image/server.commit` with `git -C server rev-parse HEAD` to make sure your Compose file matches the image. Skip the engine clone and `build` steps. Run the following command and then continue with `up` and `lab_check.py` above.

```bash
(cd image && sha256sum -c SHA256SUMS && docker image load -i vistokrat-linux-amd64.tar.gz)
```

The project name `-p vistokrat` selects the expected image tag `vistokrat-table:local` and certificate volume. The older `Preferans-Linux-Docker.zip` archive uses a different project name. Follow its [separate instructions](LINUX.md).

### Logs and shutdown

```bash
docker compose -p vistokrat -f server/compose.yaml logs --tail 60 table gateway
docker compose -p vistokrat -f server/compose.yaml down
```

Stopping the server ends test games. A normal `down` preserves the certificate and the profile volume mounted at `/players`. Adding `-v` deletes profiles and statistics and requires rebuilding clients with a new certificate. Back up `players-v1.json` only while the table is stopped. Keep this file private.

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

The CLI scripts use the mobile Dart transport with simulated build metadata. They test application `0.1.15`, both compatible engines and a rejected rules edition without launching the native Android client. For a mixed-engine test, install the two client builds with `0.1.0` and `0.1.1` on separate emulators using the same server certificate. The older engine should show an optional update. Compare scores after one deal, restart the guest app and rejoin from the same device. A pre-upgrade `/v1` build should be rejected without occupying a seat.

This section covers mobile protocol checks and play on a phone. Place a compatible `mobile/` checkout alongside the server as described in the [ICD](ICD.md). The Dart checks in `server/checks/` import `../../mobile/lib/online_api.dart`. APK builds require Python 3.11 or later and the tools listed in the client instructions. Both build paths invoke `mobile/tool/build_local.py`, which reads the version and build number from `mobile/pubspec.yaml`. On Windows, the optional `-BuildNumber` argument overrides the number for this test build only.

- **Docker.** With the Dart SDK installed, run `python3 server/lab_check.py --project vistokrat --dart` against a fresh server. Run `python3 server/lab_check.py --project vistokrat --apk` to build APKs with the Docker server’s public certificate. Find them in `mobile/build/local-apks/`.
- **Windows without Docker.** Run `pwsh -NoProfile -File .\server\build-client.ps1`. The APKs appear in `..\.runtime\pref-online\build`. While the Windows server is running, you can check the client separately.

```powershell
$root = (Get-Content ..\.runtime\pref-go\online-public.json -Raw | ConvertFrom-Json).PREF_ONLINE_ROOT
dart "-DPREF_ONLINE_ROOT=$root" server/checks/check_client.dart
```

Windows and Docker use different certificates. Rebuild the client when you change hosts or root certificates. Never transfer the private key or identity file. On Windows, DPAPI protects the private key under the current user account. A standard build without `PREF_LOCAL_ONLINE` does not receive the network permission from the test manifest.

Install the APK matching each test device’s architecture. Replace the serial number below with one from `adb devices` and supply the path to your APK.

```bash
adb -s emulator-5586 install -r /path/to/app-local-x86_64-release.apk
adb -s emulator-5586 reverse tcp:18655 tcp:18655
```

In the app, select **Играть онлайн** (Play online). Create a room on one device and enter all six digits of its code on the others. Before stopping the server, remove the port mapping on each device with `adb -s emulator-5586 reverse --remove tcp:18655`.

## 5. Manual build on GitHub

To build the image, select `Actions → Server → Run workflow` and choose the default branch. The job checks out the public `engine` repository in the same organization at the tag from `engine.rev`. No separate access token is required.

The build stops if the tag is unavailable or the package version does not match. On success, GitHub keeps the image archive, checksum, versions and both commit IDs for three days. Registry publishing and automatic deployment are disabled.
