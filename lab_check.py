"""Check this Compose project from the Android-facing side of the loopback port."""
import argparse
import base64
import hashlib
import http.client
import json
from pathlib import Path
import re
import shutil
import ssl
import subprocess
import sys
import tempfile

HERE = Path(__file__).resolve().parent
HOST = "127.0.0.1"
PORT = 18655


def require(condition, reason):
    if not condition:
        raise RuntimeError(reason)


def command(*args):
    return subprocess.run(args, cwd=HERE, check=True, stdout=subprocess.PIPE,
                          text=True, timeout=30).stdout.strip()


def inspect_service(compose, name):
    cid = command(*compose, "ps", "-q", name)
    require(re.fullmatch("[0-9a-f]{12,64}", cid), f"{name} must have one running instance")
    # Limit inspection to these two project containers, never dump their environment.
    template = "[" + ",".join("{{json ." + key + "}}" for key in (
        "Config.User", "HostConfig.NetworkMode", "NetworkSettings.Ports",
        "HostConfig.ReadonlyRootfs", "HostConfig.CapDrop", "HostConfig.SecurityOpt",
        "Mounts", "HostConfig.Tmpfs", "State.Running", "Image")) + "]"
    uid, mode, ports, readonly, dropped, opts, mounts, tmpfs, running, image = json.loads(
        command("docker", "inspect", "--format", template, cid))
    require(running and uid == "65532:65532" and readonly, f"{name}: expected read-only non-root")
    require("ALL" in dropped and "no-new-privileges:true" in opts, f"{name}: unexpected capabilities")
    paths = {m["Destination"]: m for m in mounts}
    require(all(m["Type"] in ("volume", "tmpfs") for m in mounts), "Unexpected host mount")
    transport = paths["/run/preferans"]
    if name == "table":
        require(mode == "none" and not ports, "Table must have no network")
        require(not paths["/identity"]["RW"] and "/sessions" in tmpfs, "Check storage isolation")
        require(transport["RW"], "Table cannot create its socket")
        interfaces = command(*compose, "exec", "-T", name, "cat", "/proc/net/dev")
        require([line.split(":")[0].strip() for line in interfaces.splitlines() if ":" in line]
                == ["lo"], "Table has another network interface")
        require(command("docker", "inspect", "--format", "{{.State.Health.Status}}", cid)
                == "healthy", "Table unhealthy")
    else:
        expected = {"18655/tcp": [{"HostIp": HOST, "HostPort": str(PORT)}]}
        require(ports == expected, "Unexpected published address or port")
        require(set(paths) == {"/run/preferans"} and not transport["RW"], "Unexpected gateway mount")
        status = command(*compose, "exec", "-T", name, "cat", "/proc/1/status")
        fields = dict(line.split(":", 1) for line in status.splitlines() if ":" in line)
        require(int(fields["NoNewPrivs"]) == 1 and int(fields["Seccomp"]) == 2 and
                int(fields["Seccomp_filters"]) >= 2, "Gateway process lacks its additional filter")
        # This message is emitted only after four socket calls actually returned EPERM.
        logs = command(*compose, "logs", "--no-color", "--no-log-prefix", "gateway")
        require("gateway ready: IPv4 and IPv6 socket creation denied" in logs, "Missing filter check")
    return image, transport["Name"]


def request(context, headers=None):
    connection = http.client.HTTPSConnection(HOST, PORT, context=context, timeout=6)
    try:
        connection.connect()
        require(connection.sock.version() == "TLSv1.3", "Unexpected TLS version")
        connection.request("POST", "/v2/view", b"{}", {
            "Content-Type": "application/json",
            "X-Vistokrat-App": "0.1.15",
            "X-Vistokrat-Engine": "0.1.1",
            "X-Vistokrat-Protocol": "2",
            "X-Vistokrat-Rules": "1",
            **(headers or {}),
        })
        response = connection.getresponse()
        return response.status, json.loads(response.read(4096)).get("error")
    finally:
        connection.close()


def verify_https(root):
    # No system trust store. With no trusted issuer the TLS handshake must fail.
    context = ssl.SSLContext(ssl.PROTOCOL_TLS_CLIENT)
    context.minimum_version = ssl.TLSVersion.TLSv1_3
    try:
        request(context)
    except ssl.SSLCertVerificationError:
        pass
    else:
        raise RuntimeError("Untrusted certificate accepted")
    context.load_verify_locations(cadata=base64.b64decode(root, validate=True).decode("ascii"))
    require(request(context) == (401, "invalid_session"), "Unauthenticated view not refused")
    require(request(context, {"X-Vistokrat-Rules": "2"}) == (426, "rules_mismatch"),
            "An incompatible rules edition reached the session handler")
    for headers in ({"Host": "invalid.example"}, {"Origin": "https://invalid.example"}):
        require(request(context, headers) == (403, "local_only"), "Host or Origin not refused")


def build_apk(root):
    builder = HERE.parent / "mobile" / "tool" / "build_local.py"
    require(builder.is_file(), "Expected the mobile checkout alongside server")
    runtime = HERE / ".runtime"
    runtime.mkdir(mode=0o700, exist_ok=True)
    require(not runtime.is_symlink() and runtime.resolve(strict=True) == runtime,
            "Refusing redirected APK runtime directory")
    with tempfile.TemporaryDirectory(prefix="apk-", dir=runtime) as temp:
        config = Path(temp, "public.json")
        config.write_text(json.dumps({"PREF_ONLINE_ROOT": root}), encoding="ascii")
        subprocess.run([sys.executable, "-B", builder, "--config", config], check=True)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--project", default="preferans-local")
    parser.add_argument("--dart", action="store_true", help="Run the real Dart client against a fresh table")
    parser.add_argument("--apk", action="store_true", help="Build local Android APKs with the public root")
    args = parser.parse_args()
    require(re.fullmatch(r"[a-z0-9][a-z0-9_-]*", args.project), "Bad Compose project name")
    compose = ["docker", "compose", "-f", "compose.yaml", "-p", args.project]
    table = inspect_service(compose, "table")
    gateway = inspect_service(compose, "gateway")
    require(table == gateway, "Mismatched image or socket volume")
    data = json.loads(command(*compose, "exec", "-T", "table", "/usr/local/bin/table", "public"))
    root = data["PREF_ONLINE_ROOT"]
    verify_https(root)
    if args.dart:
        dart = shutil.which("dart")
        require(dart, "Dart SDK is not on PATH")
        # A separate in-memory identity exercises Flutter's actual rejected-CA path.
        other = json.loads(command(
            "docker", "run", "--rm", "--pull=never", "--network=none", "--read-only",
            "--cap-drop=ALL", "--security-opt=no-new-privileges:true",
            "--tmpfs=/identity:rw,noexec,nosuid,nodev,size=1m,mode=0700,uid=65532,gid=65532",
            "--entrypoint=/bin/sh", table[0], "-ec",
            "/usr/local/bin/table init && /usr/local/bin/table public"))["PREF_ONLINE_ROOT"]
        require(other != root, "A distinct test CA was not created")
        client = HERE / "checks" / "check_client.dart"
        subprocess.run([dart, "-DPREF_ONLINE_ROOT=" + other, client, "--wrong-root"],
                       cwd=HERE, check=True, timeout=30)
        subprocess.run([dart, "-DPREF_ONLINE_ROOT=" + root, client],
                       cwd=HERE, check=True, timeout=240)
    if args.apk:
        build_apk(root)
    print(json.dumps({"image": table[0], "issuer_sha256": hashlib.sha256(base64.b64decode(root)).hexdigest(),
                      "port": f"{HOST}:{PORT}", "table_network": "none", "nonroot": True,
                      "readonly": True, "gateway_socket_filter": True, "tls": "1.3",
                      "refused": ["untrusted issuer", "no session", "wrong rules", "wrong host", "browser origin"]},
                     indent=2), flush=True)


def cli():
    try:
        main()
    except subprocess.CalledProcessError as error:
        # The Dart invocation contains the entire test certificate. Keep
        # diagnostics useful without echoing the command or its arguments.
        print(f"Lab check failed: {Path(error.cmd[0]).name} exit {error.returncode}", file=sys.stderr)
    except subprocess.TimeoutExpired as error:
        print(f"Lab check failed: {Path(error.cmd[0]).name} timed out after {error.timeout} s",
              file=sys.stderr)
    except (OSError, ValueError, RuntimeError, KeyError, subprocess.SubprocessError) as error:
        print(f"Lab check failed: {error}", file=sys.stderr)
    else:
        return 0
    return 1


if __name__ == "__main__":
    sys.exit(cli())
