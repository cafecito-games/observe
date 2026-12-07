# Installing Observe

## Pick a route

| Route | Works on | Needs | Use it when |
|---|---|---|---|
| **Docker image** | any Linux/macOS/Windows host with a container runtime | Docker | The host already runs containers, or nothing should touch the host toolchain. Best for a persistent server. |
| **Homebrew cask** | **macOS only** | Homebrew | Setting up on a Mac as a host service, or installing the CLI to query a remote server. |
| **Release archive** | Linux, macOS, Windows · `amd64` / `arm64` | `curl`, `tar` | Any Linux VM without Docker. The normal choice for a `systemd` install. |
| **`go install`** | anywhere with a Go toolchain | Go 1.26+ | Contributing, or needing an unreleased commit. Not for production. |

Detect the platform before choosing:

```sh
uname -sm            # Darwin arm64 | Linux x86_64 | Linux aarch64
command -v docker brew go
```

Map `uname -m` to the release arch: `x86_64` → `amd64`, `aarch64`/`arm64` → `arm64`.

## Docker image

Published per release, multi-architecture (`linux/amd64`, `linux/arm64`):

```sh
docker pull ghcr.io/cafecito-games/observe:latest
```

Tags: `vX.Y.Z` and `X.Y.Z` are immutable; `X.Y` and `latest` move only to the newest *stable*
release. **Pin `vX.Y.Z` for a server you care about** so a release cannot restart you onto a new
version unannounced.

The runtime is `gcr.io/distroless/static:nonroot`: no shell, no package manager, no `curl`. Two
consequences to plan around:

- `docker exec <container> sh` will fail. There is nothing to exec into. Debug from `docker logs`
  and from the query API.
- A container healthcheck cannot run. Probe `GET /v1/readyz` on the query listener from outside
  the container; it is exempt from bearer auth, as is `/v1/healthz`.

It runs as uid **65532** (`nonroot`). The image pre-creates `/var/lib/observe` owned by that uid,
so a fresh *named* volume inherits writable ownership and works as-is. A *bind mount* does not —
the host directory keeps its own ownership, and a root-owned one fails to open the database:

```sh
sudo chown -R 65532:65532 /srv/observe-data     # only needed for bind mounts
```

`ENTRYPOINT` is the binary, so the same image doubles as the CLI:

```sh
docker run --rm --network container:observe ghcr.io/cafecito-games/observe:latest \
  stats --url http://127.0.0.1:8081 --token "$OBSERVE_TOKEN" --json
```

Note the argument order: `docker run <image> stats …`, not `docker run <image> observe stats …`.

## Homebrew cask (macOS only)

```sh
brew install cafecito-games/tap/observe
```

This is a **cask**, and Homebrew casks do not work on Linux — on Linuxbrew it will fail. Use the
release archive there instead. The cask's postflight strips the quarantine attribute, so the
binary runs without a Gatekeeper prompt.

`brew upgrade` handles updates; `brew services` is *not* wired up, so see
[service.md](service.md) for keeping it running.

## Release archive

Assets are attached to every [release](https://github.com/cafecito-games/observe/releases) and
named `observe_<version>_<os>_<arch>.tar.gz` — `<os>` is `darwin`, `linux`, or `windows` (`.zip`
on Windows), `<arch>` is `amd64` or `arm64`, and `<version>` carries **no `v` prefix**. A
`checksums.txt` covers them all.

```sh
VERSION=1.2.3          # resolve the real one; do not guess
OS=linux               # darwin | linux
ARCH=amd64             # amd64 | arm64
BASE="https://github.com/cafecito-games/observe/releases/download/v${VERSION}"

curl -fsSLO "${BASE}/observe_${VERSION}_${OS}_${ARCH}.tar.gz"
curl -fsSLO "${BASE}/checksums.txt"
sha256sum --ignore-missing -c checksums.txt     # macOS: shasum -a 256 -c
tar -xzf "observe_${VERSION}_${OS}_${ARCH}.tar.gz" observe
sudo install -m 0755 observe /usr/local/bin/observe
```

Resolve the latest version rather than hardcoding one:

```sh
VERSION=$(curl -fsSL https://api.github.com/repos/cafecito-games/observe/releases/latest \
  | sed -n 's/.*"tag_name": *"v\([^"]*\)".*/\1/p')
```

Verify the checksum — it is two lines and it is the only thing standing between a truncated
download and a confusing crash later.

**On macOS**, a manually downloaded binary is quarantined and will be blocked by Gatekeeper. The
Homebrew cask handles this; a tarball does not:

```sh
xattr -dr com.apple.quarantine /usr/local/bin/observe
```

## `go install`

```sh
go install github.com/cafecito-games/observe/cmd/observe@latest
```

Requires Go 1.26 or later and puts the binary in `$(go env GOPATH)/bin`, which may not be on
`PATH`. This route does **not** stamp build metadata, so `observe version` reports
`dev` / `none` / `unknown` — expected, not a broken install. Prefer a release for anything
long-lived.

## Confirm the install

```sh
observe version --json      # or: docker run --rm ghcr.io/cafecito-games/observe:latest version --json
observe describe --json     # machine-readable map of every command and flag
```

`observe describe --json` is the authoritative flag reference for the installed build. Read it
instead of guessing a flag that a doc might have renamed.

Exit codes across the whole CLI: `0` success, `1` runtime or API failure, `2` usage or flag error.
JSON goes to stdout, logs and diagnostics strictly to stderr.
