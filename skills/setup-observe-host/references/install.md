# Installing Observe Scout

`observe-scout` is Linux-only (`amd64` and `arm64`, `CGO_ENABLED=0`). It reads `/proc` and `/sys`
and is not supported on macOS or Windows.

## Pick a route

| Route | Works on | Needs | Use it when |
| --- | --- | --- | --- |
| **`.deb` package** | Debian, Ubuntu | `curl`, `apt-get` | Any Debian-family host. Installs binary, user, `adm` membership, config templates, state dir, and `systemd` unit. |
| **`.rpm` package** | RHEL, Fedora, Rocky, Alma | `curl`, `dnf` / `rpm` | Any RHEL-family host. Installs binary, user, config templates, state dir, and `systemd` unit. |
| **Release tarball** | Any Linux `amd64` / `arm64` | `curl`, `tar` | Minimal Linux distros without `dpkg`/`rpm` (Alpine, custom images). Requires manual user/unit setup. |
| **`go install`** | Any Linux with Go 1.26+ | Go toolchain | Development or unreleased commits only. Not for production. |

Detect the host platform before choosing:

```sh
uname -sm
cat /etc/os-release | grep -E '^(ID|ID_LIKE|VERSION_ID)='
command -v apt-get dnf rpm systemctl go
```

Map `uname -m` to release arch: `x86_64` -> `amd64`, `aarch64` -> `arm64`.

## Resolve the latest release version

Always resolve the latest version instead of guessing:

```sh
VERSION=$(curl -fsSL https://api.github.com/repos/cafecito-games/observe/releases/latest \
  | sed -n 's/.*"tag_name": *"v\([^"]*\)".*/\1/p')
test -n "$VERSION" || { echo "failed to resolve version" >&2; exit 1; }
BASE="https://github.com/cafecito-games/observe/releases/download/v${VERSION}"
```

## Debian / Ubuntu (`.deb`)

```sh
ARCH=$(dpkg --print-architecture)
curl -fsSLO "${BASE}/observe-scout_${VERSION}_linux_${ARCH}.deb"
curl -fsSLO "${BASE}/checksums.txt"
sha256sum --ignore-missing -c checksums.txt
sudo apt-get install -y "./observe-scout_${VERSION}_linux_${ARCH}.deb"
```

## RHEL / Fedora / Rocky / Alma (`.rpm`)

```sh
ARCH=$(uname -m | sed 's/x86_64/amd64/;s/aarch64/arm64/')
curl -fsSLO "${BASE}/observe-scout_${VERSION}_linux_${ARCH}.rpm"
curl -fsSLO "${BASE}/checksums.txt"
sha256sum --ignore-missing -c checksums.txt
sudo dnf install -y "./observe-scout_${VERSION}_linux_${ARCH}.rpm"
```

Both packages create:

- `/usr/bin/observe-scout`
- `/etc/observe-scout/observe-scout.yaml` (`0644`, `root:root`, `noreplace`)
- `/etc/observe-scout/observe-scout.env` (`0600`, `observe-scout:observe-scout`, `noreplace`)
- `/lib/systemd/system/observe-scout.service`
- `/var/lib/observe-scout` (`0750`, `observe-scout:observe-scout`)
- system user/group `observe-scout` (added to `adm` when `adm` exists)

## Release tarball (`.tar.gz`)

```sh
ARCH=$(uname -m | sed 's/x86_64/amd64/;s/aarch64/arm64/')
curl -fsSLO "${BASE}/observe-scout_${VERSION}_linux_${ARCH}.tar.gz"
curl -fsSLO "${BASE}/checksums.txt"
sha256sum --ignore-missing -c checksums.txt
tar -xzf "observe-scout_${VERSION}_linux_${ARCH}.tar.gz" observe-scout
sudo install -m 0755 observe-scout /usr/bin/observe-scout
```

When using the tarball route, create the `observe-scout` system user, group, and state directory
now so Step 2 (`configure.md`) can set `observe-scout:observe-scout` ownership on the env file:

```sh
sudo groupadd --system observe-scout
sudo useradd --system --gid observe-scout --home-dir /var/lib/observe-scout \
  --no-create-home --shell /usr/sbin/nologin --comment "Observe Scout telemetry agent" observe-scout
if getent group adm >/dev/null 2>&1; then sudo usermod -aG adm observe-scout; fi
sudo install -d -o observe-scout -g observe-scout -m 0750 /var/lib/observe-scout
```

You will install the `systemd` unit in [service.md](service.md).

## `go install` (development only)

```sh
GOWORK=off go install github.com/cafecito-games/observe/scout/cmd/observe-scout@latest
```

`go install` does not stamp release version metadata (`observe-scout version` reports `dev`).

## Confirm the install

```sh
observe-scout version --json
```

Exit codes across the CLI: `0` success, `1` runtime/validation failure, `2` usage/flag error.
JSON goes to stdout; warnings and errors go strictly to stderr.
