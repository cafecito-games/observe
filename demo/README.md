# Observe demo recording

A scripted, reproducible [asciinema](https://asciinema.org) demo of Observe: envelope
ingestion, CLI querying, and the interactive TUI.

Everything in the recording is real. `demo/record.sh` builds the binary, starts a real
`observe serve` against a throwaway SQLite data directory, sends real Sentry envelopes,
and drives a real `observe top` session. Nothing is faked or pre-rendered.

## Requirements

| Tool | Why | Install |
| --- | --- | --- |
| Go 1.26+ | builds `observe` | `brew install go` |
| `tmux` 3.x | hosts the driven pane | `brew install tmux` |
| `asciinema` 3.x | records the session | `brew install asciinema` |
| `agg` (optional) | renders the GIF | `brew install agg` |

## Record

```sh
demo/record.sh                  # writes demo/observe-demo.cast and demo/observe-demo.gif
demo/record.sh --no-gif         # cast only
demo/record.sh --pace 1.4       # stretch every pause by 40% (easier to read)
demo/record.sh --type-delay 0.05  # slower typing
demo/record.sh --size 132x38    # different terminal geometry (default 152x38)
demo/record.sh --keep           # keep the temp run directory for debugging
demo/record.sh --out /tmp/demo  # write the cast/gif somewhere else
```

Playback:

```sh
asciinema play demo/observe-demo.cast
```

The recording runs headlessly, so it does not take over your terminal and it is safe to
run in CI. Ports `18080` (ingest) and `18081` (query) must be free.

## Layout

| File | Role |
| --- | --- |
| `record.sh` | orchestration: build, config, server, tmux, asciinema, `agg` |
| `scenes.sh` | the choreography — the demo "script", edit this to change the story |
| `lib.sh` | tmux keystroke helpers (`run_command`, `narrate`, `press`, `beat`) |
| `observe.demo.yaml.template` | server config; `__DATA_DIR__` is rendered per run |

## What the demo shows

1. **Serve** — one static binary starting the split ingest/query listeners.
2. **Ingest** — `observe send metric|log|event` over the Sentry envelope protocol, then
   `observe send demo` seeding five minutes of game-server telemetry with a correlated
   trace, a player `/bug` report, and release sessions.
3. **Query** — `observe metrics names`, DDSketch quantiles rendered as a Unicode Braille
   chart, FTS5 log search, grouped issues, and trace listing.
4. **TUI** — a live feed streaming into `observe top`: overview KPIs, Metrics Explorer
   aggregation cycling, log search and live tail with trace jump, issue drawer and
   resolve, span waterfall, alert states, and the keybinding overlay.

## Editing the story

`scenes.sh` reads top to bottom as the storyboard. Helpers:

- `narrate "text"` — types a shell comment as an on-screen caption.
- `run_command "cmd" [settle]` — types and runs a command, then waits `settle` seconds.
- `press <key> [settle]` — one keystroke into a full-screen program; named tmux keys
  (`Enter`, `Escape`, `Space`, `C-c`) are forwarded, anything else is typed literally.
- `press_each "text" [settle]` — types into a TUI prompt such as the search field.
- `beat <seconds>` — a pause, scaled by `--pace`.
- `wait_for_text <pattern> [timeout]` — blocks until the pane shows a pattern, so the
  script stays in sync instead of relying on fixed sleeps.
