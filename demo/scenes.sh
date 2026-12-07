#!/usr/bin/env bash
# Choreography for the Observe asciinema demo — the storyboard. Edit this file to
# change the story; demo/record.sh owns the plumbing.
#
# Run by demo/record.sh inside the recording: it drives the recorded tmux pane
# with synthetic keystrokes. Every command shown is executed for real against a
# real `observe serve` process started by the same script.
#
# Keep typed lines under ~145 columns so nothing wraps at the 152-column default.
#
# Required environment: TMUX_SOCKET, TMUX_TARGET, DEMO_LIB.

set -uo pipefail

# shellcheck source=demo/lib.sh
. "$DEMO_LIB"

# Do not type until the recorder has attached, or the opening seconds are lost.
wait_for_client 60
wait_for_text '❯' 30 || true
beat 1.0

# ---------------------------------------------------------------- act 1: serve
narrate "Observe: one static Go binary. Sentry-compatible ingest, SQLite storage, CLI + TUI." 0.6
run_command "observe version" 1.3

narrate "Start the split ingest + query listeners." 0.6
run_command "observe serve --config observe.yaml --log-level info > serve.log 2>&1 &" 2.0
run_command "observe projects" 1.9

# -------------------------------------------------------- act 2: send telemetry
narrate "Ship telemetry over the Sentry envelope protocol — no SDK required." 0.7
run_command "observe send metric game.tick.duration_ms 18.4 --type distribution --unit millisecond --service gameserver --server node-1" 1.2
run_command "observe send log 'slow tick: 54.8ms over budget' --level warn --service gameserver --server node-1" 1.2
run_command "observe send event 'flush timed out' --exception-type '*gamestore.WriteConflictError'" 1.4

narrate "Seed 5 minutes of game-server telemetry: metrics, logs, a trace, a /bug report, sessions." 0.7
run_command "observe send demo --server node-1" 2.2

# --------------------------------------------------------------- act 3: query
narrate "It is all queryable from the CLI, with --json everywhere for scripts and agents." 0.7
run_command "observe metrics names --project game-server" 2.0

narrate "p50/p95/p99 from mergeable DDSketches, drawn as a Unicode Braille chart." 0.7
run_command "observe metrics query game.tick.duration_ms --agg p50,p95,p99 --since 15m --step 10s --chart --threshold 45" 3.4

narrate "FTS5 full-text log search, grouped error issues, trace correlation." 0.7
run_command "observe logs query --project game-server --q 'slow tick' --since 30m" 2.1
run_command "observe issues list --project game-server" 1.9
run_command "observe traces list --project game-server --since 30m" 1.9

# ------------------------------------------------------------------ act 4: TUI
narrate "Now a live feed, and the interactive TUI on top of it." 0.7
run_command "observe send demo --live --interval 1s > live.log 2>&1 &" 1.2
run_command "clear && observe top --refresh 2s --range 15m" 0.2

wait_for_text 'Overview' 25 || true
beat 2.5

# Overview: KPI sparklines, tick-latency chart, slowest ECS systems, alerts, logs.
press t 1.9     # widen the lookback window
press Space 1.3 # pause live updates
press Space 1.5 # resume

press 2 2.0 # Metrics Explorer
press j 0.5
press j 0.5
press j 0.5
press j 1.3 # land on game.tick.duration_ms
press a 1.7  # cycle the aggregation set
press a 1.7

press 3 2.0 # Logs & live tail
press "/" 0.6
press_each "flush" 0.6
press Enter 2.1 # FTS5 search, applied live
press l 1.5     # cycle the level filter
press T 2.3     # jump from the selected log to its trace

press 4 2.0 # Issues & feedback
press j 0.5
press j 0.7     # the seeded error, which carries a full stacktrace
press Enter 2.3 # issue drawer: stacktrace + breadcrumbs
press Escape 0.7
press x 1.5     # resolve the issue
press f 2.0     # player /bug feedback
press f 1.1

press 5 2.0 # Traces & releases
press j 0.7
press Enter 2.3 # span waterfall + correlated logs and errors
press Escape 0.9

press 6 2.3 # Alerts & health

press "?" 2.4 # keybinding overlay
press Escape 0.7

press 1 1.8 # back to the overview
beat 1.2
press q 1.2

# ---------------------------------------------------------------- act 5: close
run_command "kill %2 2>/dev/null; observe stats | head -16" 2.3
narrate "One binary, one SQLite file, a few hundred KiB for 5 minutes of telemetry." 0.8
narrate "github.com/cafecito-games/observe" 2.2

run_command "exit" 0.8
