# Verifying the setup

A server that answers `/v1/readyz` has proven almost nothing. Push telemetry through the real
ingest path and read it back through the real query path, then check that the query port is
actually closed to strangers. Do all five checks; the fourth is the one that matters most.

Set these once for the session (never echo them):

```sh
export OBSERVE_URL="http://127.0.0.1:8081"
export OBSERVE_TOKEN="$OBSERVE_QUERY_TOKEN"     # same secret, different variable name
export OBSERVE_DSN="http://<public_key>@127.0.0.1:8080/1"
```

`OBSERVE_QUERY_TOKEN` is what the *server* reads via `query_token_env`; `OBSERVE_TOKEN` is what
the *CLI* reads. They must carry the same value, and forgetting the second is the usual cause of
an unexplained `401` right after a successful install.

## 1. The server is listening and ready

```sh
curl -fsS "$OBSERVE_URL/v1/readyz"      # {"status":"ready"}
```

`/v1/readyz` checks the store too, so a `200` means SQLite opened. It is exempt from bearer auth,
which is why it is safe for an external probe and why it cannot stand in for check 4.

## 2. Ingest accepts an envelope

Send one of each item type the server handles differently:

```sh
observe send log "observe setup verification" --level warn --service setup --json
observe send metric setup.verification_ms 18.4 \
  --type distribution --unit millisecond --service setup --server node-1 --json
observe send event "setup verification error" --exception-type "*setup.VerifyError" --json
```

Each returns `"status": "accepted"` with an `items_sent` count. `accepted` means the ingest
listener took the envelope — not that it reached storage. That is check 3.

A `401`/`403` here means the DSN public key does not match any `public_keys_env` value. A
connection refused means `ingest_addr` is not bound where you think, or a firewall is in the way.

## 3. Storage and the query API round-trip it

Writes flush on `flush_interval` (default `500ms`), so wait a moment, then read all three back:

```sh
sleep 2
observe logs query --project <slug> --q "verification" --since 15m --json
observe metrics query setup.verification_ms --project <slug> --agg p50,max --since 15m --step 1m --json
observe issues list --project <slug> --json
observe stats --json
```

Expect the log line, a series point with `p50` and `max` of `18.4`, one grouped issue, and
`stats` showing `envelopes_accepted: 3` with `envelopes_rejected: 0`. A non-zero
`dropped_on_backpressure` or a growing `queue_depth` on an idle server means something is wrong
with storage, not with ingest.

`observe metrics names --project <slug> --json` lists what the server knows about; use it when a
metric query comes back empty to tell "nothing ingested" apart from "wrong metric name."

## 4. The query port rejects unauthenticated requests

**This is the check that catches the dangerous misconfiguration.** An empty `query_token_env`
leaves the entire read API open, and nothing else in this list notices:

```sh
curl -s -o /dev/null -w '%{http_code}\n' "$OBSERVE_URL/v1/stats"        # must be 401
curl -s -o /dev/null -w '%{http_code}\n' \
  -H "Authorization: Bearer $OBSERVE_TOKEN" "$OBSERVE_URL/v1/stats"      # must be 200
```

A `200` on the first command means the server never received a token and auth is **disabled for
every endpoint**. Do not continue and do not describe the setup as finished. Fix the environment
file or the unit's `EnvironmentFile=` / `--env-file`, restart, and re-run this check.

Also confirm the bind address is what you intended, from the host:

```sh
ss -ltnp | grep -E ':8080|:8081'        # macOS: lsof -nP -iTCP -sTCP:LISTEN | grep -E '8080|8081'
```

`:8081` should show `127.0.0.1` or a private address — never `0.0.0.0` or `*` unless the user
explicitly asked for that and understands it is one static token away from a full data dump.

## 5. It survives a restart

Persistence is the other thing that fails silently. Restart the service, not the process, and
confirm the data is still there:

```sh
sudo systemctl restart observe      # or: docker compose restart
sleep 3
observe logs query --project <slug> --q "verification" --since 15m --json
```

For Docker, prove the *volume* rather than the container by replacing it outright, which is what
an upgrade does:

```sh
docker compose down && docker compose up -d
sleep 5
observe logs query --project <slug> --q "verification" --since 15m --json
```

If the log line is gone, the data directory is not on a volume. Everything ingested so far is
already lost, and so is everything ingested before anyone notices.

Finally, check the shutdown path is not being truncated:

```sh
time docker stop observe      # or: time sudo systemctl stop observe
```

A clean stop on an idle server takes about a second. If it takes ~10s and the exit code is 137,
`SIGKILL` won the race and the stop timeout is too low.

## Troubleshooting

Exact messages from the server, and what each actually means:

| Message | Cause |
|---|---|
| `load config: projects[0] (1): at least one public key is required` | The variable named in `public_keys_env` is not exported. The environment file was not loaded. |
| `load config: at least one project must be configured` | Empty or missing `projects:`. |
| `load config: read config "x.yaml": open x.yaml: no such file or directory` | Wrong `--config` path. In a container, the file was not bind-mounted to where the command looks. |
| `load config: parse config yaml: …` | YAML syntax error at the reported line. |
| `load config: projects[1]: duplicate project id "1"` | Two projects share an `id`. Also `duplicate project slug "a"` — and remember `slug` defaults to `id`, so two projects can collide on a slug neither one spells out. |
| `run server: listen ingest "…": bind: address already in use` | Something already holds the port — often a previous foreground run that was never stopped. |
| `open storage: create partitions directory: mkdir …: permission denied` | `data_dir` is not writable by the service user. Under systemd, also check `ReadWritePaths`. In Docker, the bind mount is not owned by uid 65532. |
| `--config is required` (exit 2) | `serve` was called with no `--config`. |

Other symptoms:

| Symptom | Cause |
|---|---|
| Server starts and logs nothing at all | Normal. The default `--log-level` is `warn` and the startup line is `info`. Add `--log-level info`. |
| `401` from every CLI command | `OBSERVE_TOKEN` unset or different from `OBSERVE_QUERY_TOKEN`. |
| `200` with no token (see check 4) | `query_token_env` resolved empty. Auth is off. |
| Query port unreachable from another host, container healthy | `query_addr` is `127.0.0.1:8081` inside a container. Use `:8081` and publish the port deliberately. |
| `docker exec … sh` fails with `executable file not found` | Expected. The image is distroless and has no shell. Use `docker logs` and the query API. |
| Browser SDK blocked by CORS | The project needs `allowed_origins`. |
| `observe version` reports `dev`/`none`/`unknown` | Installed via `go install`, which does not stamp build metadata. Not a broken install. |
| Newest metrics missing after a restart | Shutdown was cut short. Raise `--stop-timeout` / `TimeoutStopSec` / `stop_grace_period` above 15s. |

## Clean up after verifying

The verification telemetry sits in a real partition and will age out with
`retention_days`. If the user wants a pristine server, stop it, delete the data directory (or
`docker volume rm` the named volume), and start it again — it recreates `meta.db`, `partitions/`,
and `attachments/` on boot. Mention this rather than doing it unasked; on an existing server it
would destroy real telemetry.
