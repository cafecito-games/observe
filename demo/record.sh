#!/usr/bin/env bash
# Record a scripted, fully reproducible asciinema demo of Observe.
#
# Everything shown in the recording really happens: this script builds the
# binary, starts a real `observe serve` against a throwaway SQLite data
# directory, then drives a tmux pane with synthetic keystrokes while asciinema
# records it headlessly.
#
# Usage:
#   demo/record.sh                 # record demo/observe-demo.cast (+ .gif)
#   demo/record.sh --no-gif        # skip the agg GIF render
#   demo/record.sh --keep          # keep the run directory for inspection
#   demo/record.sh --pace 1.4      # slow every pause down by 40%
#   demo/record.sh --out /tmp/demo # choose where the .cast/.gif land

set -euo pipefail

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
DEMO_DIR="$REPO_ROOT/demo"
OUT_DIR="$DEMO_DIR"
COLUMNS_SIZE=152
ROWS_SIZE=38
RENDER_GIF=1
KEEP_RUN_DIR=0
PACE_FACTOR=1.0
TYPE_DELAY_SECONDS=0.028

INGEST_PORT=18080
QUERY_PORT=18081
QUERY_TOKEN="demo-query-token"
GAME_SERVER_KEY="demopublickeygameserver"
GAME_CLIENT_KEY="demopublickeygameclient"

while [ $# -gt 0 ]; do
	case "$1" in
	--no-gif) RENDER_GIF=0 ;;
	--keep) KEEP_RUN_DIR=1 ;;
	--pace)
		PACE_FACTOR="$2"
		shift
		;;
	--type-delay)
		TYPE_DELAY_SECONDS="$2"
		shift
		;;
	--size)
		COLUMNS_SIZE="${2%x*}"
		ROWS_SIZE="${2#*x}"
		shift
		;;
	--out)
		OUT_DIR="$2"
		shift
		;;
	-h | --help)
		sed -n '2,20p' "${BASH_SOURCE[0]}" | sed 's/^# \{0,1\}//'
		exit 0
		;;
	*)
		echo "record.sh: unknown argument: $1" >&2
		exit 2
		;;
	esac
	shift
done

for tool in go tmux asciinema; do
	command -v "$tool" >/dev/null 2>&1 || {
		echo "record.sh: required tool not found: $tool" >&2
		exit 1
	}
done
if [ "$RENDER_GIF" -eq 1 ] && ! command -v agg >/dev/null 2>&1; then
	echo "record.sh: agg not found; rendering the .cast only (install with 'brew install agg')" >&2
	RENDER_GIF=0
fi

# Fail before building if a previous run (or anything else) still holds the demo
# ports, instead of silently recording against someone else's server.
listening_pids() {
	lsof -t -nP -iTCP:"$1" -sTCP:LISTEN 2>/dev/null
}
for port in "$INGEST_PORT" "$QUERY_PORT"; do
	if [ -n "$(listening_pids "$port")" ]; then
		echo "record.sh: port $port is already in use by PID(s) $(listening_pids "$port" | tr '\n' ' ')" >&2
		echo "record.sh: stop that process (a leaked demo server?) and try again" >&2
		exit 1
	fi
done

RUN_DIR="$(mktemp -d "${TMPDIR:-/tmp}/observe-demo.XXXXXX")"
TMUX_SOCKET="$RUN_DIR/tmux.sock"
SESSION_NAME="observe-demo"
TMUX_TARGET="$SESSION_NAME:0.0"
CAST_FILE="$OUT_DIR/observe-demo.cast"
GIF_FILE="$OUT_DIR/observe-demo.gif"

cleanup() {
	tmux -S "$TMUX_SOCKET" kill-server 2>/dev/null || true
	# The recorded shell owns `observe serve` and the live feed, and it started
	# them with a relative config path, so match them by what they hold open and
	# by the binary this run built rather than by command line.
	for port in "$INGEST_PORT" "$QUERY_PORT"; do
		for pid in $(listening_pids "$port"); do
			kill "$pid" 2>/dev/null || true
		done
	done
	pkill -f "$RUN_DIR/bin/observe" 2>/dev/null || true
	if [ "$KEEP_RUN_DIR" -eq 1 ]; then
		echo "record.sh: run directory kept at $RUN_DIR" >&2
	else
		rm -rf "$RUN_DIR"
	fi
}
trap cleanup EXIT

echo "record.sh: run directory $RUN_DIR"
mkdir -p "$RUN_DIR/bin" "$RUN_DIR/data" "$OUT_DIR"

echo "record.sh: building observe (CGO_ENABLED=0)"
# Stamp the build so `observe version` reads like a release rather than "dev".
DEMO_COMMIT="$(cd "$REPO_ROOT" && git rev-parse --short HEAD 2>/dev/null || echo unknown)"
DEMO_DATE="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
DEMO_VERSION="$(cd "$REPO_ROOT" && git describe --tags --abbrev=0 2>/dev/null || echo 0.1.0)"
(cd "$REPO_ROOT" && CGO_ENABLED=0 go build \
	-ldflags "-X main.version=$DEMO_VERSION -X main.commit=$DEMO_COMMIT -X main.date=$DEMO_DATE" \
	-o "$RUN_DIR/bin/observe" ./cmd/observe)

sed "s|__DATA_DIR__|$RUN_DIR/data|g" "$DEMO_DIR/observe.demo.yaml.template" >"$RUN_DIR/observe.yaml"

# The recorded shell gets a clean, minimal, branded prompt and no user rc files,
# so the recording looks the same on every machine.
cat >"$RUN_DIR/bashrc" <<'BASHRC'
# A two-column prompt keeps long commands from wrapping.
PS1=$'\001\033[38;5;39m\002❯\001\033[0m\002 '
PS2='> '
unset PROMPT_COMMAND
export HISTFILE=/dev/null
set +o history
BASHRC

cat >"$RUN_DIR/profile.sh" <<ENVFILE
export PATH="$RUN_DIR/bin:\$PATH"
export OBSERVE_QUERY_TOKEN="$QUERY_TOKEN"
export OBSERVE_KEY_GAME_SERVER="$GAME_SERVER_KEY"
export OBSERVE_KEY_GAME_CLIENT="$GAME_CLIENT_KEY"
export OBSERVE_URL="http://127.0.0.1:$QUERY_PORT"
export OBSERVE_TOKEN="$QUERY_TOKEN"
export OBSERVE_DSN="http://$GAME_SERVER_KEY@127.0.0.1:$INGEST_PORT/1"
export TERM=xterm-256color
export CLICOLOR_FORCE=1
# macOS bash 3.2 otherwise greets every interactive shell with a zsh advert.
export BASH_SILENCE_DEPRECATION_WARNING=1
cd "$RUN_DIR"
ENVFILE

echo "record.sh: starting tmux session ${COLUMNS_SIZE}x${ROWS_SIZE}"
cat "$RUN_DIR/profile.sh" "$RUN_DIR/bashrc" >"$RUN_DIR/demo.bashrc"
tmux -S "$TMUX_SOCKET" -f /dev/null new-session -d \
	-s "$SESSION_NAME" -x "$COLUMNS_SIZE" -y "$ROWS_SIZE" \
	"bash --noprofile --rcfile '$RUN_DIR/demo.bashrc' -i"
tmux -S "$TMUX_SOCKET" set-option -t "$SESSION_NAME" -g status off
tmux -S "$TMUX_SOCKET" set-option -t "$SESSION_NAME" -g default-terminal xterm-256color
tmux -S "$TMUX_SOCKET" set-option -t "$SESSION_NAME" -g history-limit 5000

export TMUX_SOCKET TMUX_TARGET
export DEMO_LIB="$DEMO_DIR/lib.sh"
export PACE="$PACE_FACTOR"
export TYPE_DELAY="$TYPE_DELAY_SECONDS"

# Drive the pane from here while asciinema records the attached client.
bash "$DEMO_DIR/scenes.sh" &
DRIVER_PID=$!

echo "record.sh: recording to $CAST_FILE"
asciinema rec \
	--overwrite \
	--headless \
	--quiet \
	--window-size "${COLUMNS_SIZE}x${ROWS_SIZE}" \
	--idle-time-limit 2 \
	--title "Observe — Sentry-compatible observability in one Go binary" \
	--command "tmux -S '$TMUX_SOCKET' attach-session -t '$SESSION_NAME'" \
	"$CAST_FILE"

wait "$DRIVER_PID" 2>/dev/null || true

if [ ! -s "$CAST_FILE" ]; then
	echo "record.sh: recording produced no output" >&2
	exit 1
fi

if [ "$RENDER_GIF" -eq 1 ]; then
	echo "record.sh: rendering $GIF_FILE"
	agg \
		--font-size 14 \
		--line-height 1.35 \
		--theme asciinema \
		--speed 1.0 \
		--fps-cap 20 \
		--idle-time-limit 2 \
		"$CAST_FILE" "$GIF_FILE"
fi

echo
echo "record.sh: done"
echo "  cast: $CAST_FILE"
[ "$RENDER_GIF" -eq 1 ] && echo "  gif:  $GIF_FILE"
echo "  play: asciinema play $CAST_FILE"
