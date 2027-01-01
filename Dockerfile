# Build with context set to the Preferans project root.
FROM rust:1-bookworm@sha256:2c873f08f668851095c2df73442a1a3097ba696d5a3ad46b05b52b69cf6b2e19 AS engine
WORKDIR /src
COPY engine/Cargo.toml engine/Cargo.lock ./
COPY engine/src ./src
COPY server/engine.rev ./
RUN --mount=type=cache,target=/usr/local/cargo/registry \
    --mount=type=cache,target=/src/target \
    package=$(cargo pkgid --locked) && \
    tag=$(sed 's/\r$//' engine.rev) && \
    { test "$tag" = "v${tag#v}" && test "${package##*#}" = "preferans_engine@${tag#v}" || \
      { echo "Engine package does not match server/engine.rev" >&2; exit 1; }; } && \
    cargo build --locked --release --jobs 3 --bin room && cp target/release/room /room

FROM golang:1.27-bookworm@sha256:d545147393d9f53226bb60624f0f53a6173493c9d3eb456ec800e15b9152036e AS server
WORKDIR /src
ENV CGO_ENABLED=1 GOTOOLCHAIN=local
RUN apt-get update && apt-get install -y --no-install-recommends libseccomp-dev
COPY server/go.mod server/engine.rev server/VERSION server/revision.go ./
COPY server/cmd/table/*.go ./cmd/table/
COPY --from=engine /room /room
RUN --network=none --mount=type=cache,target=/root/.cache/go-build \
    go vet -tags preferans_docker ./... && \
    TABLE_ENGINE=/room TABLE_TMP=/tmp go test -count=1 -tags preferans_docker -timeout 120s ./... && \
    go build -tags preferans_docker -trimpath -ldflags="-s -w" -o /table ./cmd/table && \
    cp -L "$(gcc -print-file-name=libseccomp.so)" /libseccomp.so.2

FROM debian:bookworm-slim@sha256:8fc23199a66929a35c183c2592c022cd5a99f07fd512fc0e1b9cee4b7329fe2c
RUN --network=none install -d -m 0700 -o 65532 -g 65532 /identity /sessions /players
COPY --from=engine /room /usr/local/bin/room
COPY --from=server /table /usr/local/bin/table
COPY --from=server /libseccomp.so.2 /usr/lib/libseccomp.so.2
ENV TABLE_ENGINE=/usr/local/bin/room TABLE_TMP=/sessions TMPDIR=/sessions
USER 65532:65532
ENTRYPOINT ["/usr/local/bin/table"]
CMD ["serve"]
