# Native Symbolication — iOS, Android and MinGW Windows Debug Files

**Status:** Design approved, extended for MinGW PE symbol files
**Date:** 2026-12-08
**Scope:** new `symbolic/` module, `server/internal/protocol`, `server/internal/symbolicate`,
`server/internal/difstore`, `server/internal/storage`, `server/internal/archive`,
`server/internal/server`, `sdk/go/client`, `cli/cmd/observe`

---

## 1. Purpose

`SPEC.md` §1 lists server-side symbolication as a v1 non-goal: raw stack traces are stored intact
and symbolicated offline. This design reverses that for one bounded case — native crashes from the
`uzir` Godot client's iOS and Android exports.

The motivation is not readability. It is grouping.

`ComputeFingerprint` (`server/internal/protocol/fingerprint.go:126`) groups an event on
`(project, exception.type, top in-app frame module/filename/function)`. Frames from `sentry-cocoa`
and `sentry-native` carry `package`, `instruction_addr`, `image_addr` and `symbol_addr`. They do
not carry `module`, `filename` or `abs_path`, and in a stripped release build they carry no
`function` either — and `extractFrames` (`decode.go:1054`) does not read `package` at all. So
`frameIsEmpty` is true for every frame, `topInAppFrame` returns false, and fingerprinting falls
through to the `exception-value` tier, where `NormalizeMessage` scrubs the fault address to
`<hex>`.

The consequence is that **every native crash sharing a signal type collapses into a single issue
group**, regardless of where it crashed. Issue counts, `new_issue` alerts, and the GitHub issue
links added in #160 are all meaningless for native clients today. Symbolication is the
prerequisite for fixing that: grouping can only work if the fingerprint sees real function names.

### Goals

- Native crashes from the iOS and Android Godot exports arrive with resolved function, file, line
  and inline frames. The symbol library also indexes AMD64 MinGW Windows images for clients
  that send pre-unwound frames and image metadata (§5.3).
- Those resolved frames feed `ComputeFingerprint`, so distinct native bugs occupy distinct issue
  groups and the same bug keeps its group across releases.
- Debug files are uploaded from CI or a workstation with a first-party `observe` command.
- The server never parses DWARF, never stores an unprocessed debug file, and never allocates more
  than a symcache lookup. `observe-server` remains viable on a 1 GB VM.
- Symbolication never fails an event. A missing or broken debug file degrades to an unsymbolicated
  event with a recorded status, repairable later.
- Everything stays `CGO_ENABLED=0` pure Go with no third-party runtime dependency in `sdk/go`.

### Non-Goals

- **JavaScript source maps and `@sentry/react`.** Deferred to a follow-up spec (§11). Neither
  `apps/admin/frontend` nor `apps/website` has `@sentry/react` installed, so there is nothing to
  symbolicate yet. The deferred half has its own unsolved question: debug IDs require bundler-side
  injection, and the native-upload decision taken here opts out of `@sentry/vite-plugin`.
- **Minidumps and stackwalking.** `client/addons/sentry/sentry.gdextension` ships
  `crashpad_handler` for `linux/x86_64` only. iOS loads `Sentry.xcframework` (sentry-cocoa, which
  unwinds on-device via SentryCrash) and Android loads `sentry_android_godot_plugin.aar` plus
  `libsentry.android.*.so` (sentry-native, which also unwinds on-device). Both send ordinary
  `event` items with pre-unwound frames and `debug_meta.images`. No minidump parser, stack
  scanner, CFI unwinder or PDB reader is needed for the supported platforms.
- **Other desktop formats.** macOS and Linux desktop exports, Windows system symbols, MSVC/PDB,
  32-bit and ARM PE images remain out of scope. MinGW PE support requires no minidump parsing.
- **Proguard / R8 deobfuscation.** No `minifyEnabled` or proguard configuration exists anywhere in
  `uzir/client/`, so the Godot Android shell's Java frames are not obfuscated.
- **Apple and Android system symbols.** Sentry resolves these from hosted symbol servers. Frames
  in `libsystem`, `UIKit` and friends stay unsymbolicated. Crashes land in Godot or uzir code, so
  this is acceptable; §7.3 depends on it being acceptable.
- **`sentry-cli` protocol compatibility.** Uploads use first-party `observe` commands, not the
  chunked-upload protocol. `@sentry/vite-plugin`, `sentry-fastlane-plugin` and
  `sentry-android-gradle-plugin` will not work against Observe. §11 revisits this.
- **Swift demangling.** No pure-Go Swift demangler exists. Swift symbols remain mangled; this
  affects only sentry-cocoa's own internal frames.
- **Regrouping existing events.** Changing the fingerprint changes `group_id`. See §9.

---

## 2. Architecture

The expensive work runs where the capacity is. The CLI parses DWARF on the CI runner or
workstation and uploads a derived index; the original never reaches the server.

```
CI runner / workstation                           observe-server ($5 VM)
───────────────────────────────────────           ────────────────────────────────
observe difs upload <dSYM>
  parse Mach-O/ELF/PE + DWARF
  build symcache (inline-aware)
  demangle, deduplicate strings
  POST symcache + metadata          ─────────►    store symcache, insert debug_files row
  request presigned PUT             ─────────►    sign with existing SigV4 code
  PUT original ──────────────────────────────►    Linode Object Storage (bypasses the VM)
```

A Godot build with `debug_symbols=yes` carries hundreds of megabytes to low gigabytes of DWARF.
Walking every DIE and line program to build an inline-aware index is minutes of CPU and, done
carelessly with `debug/dwarf`, multiple gigabytes of live heap — which on a 1 GB instance does not
degrade, it OOMs and takes alerting, querying and ingest down with it. Uploading the original to
the VM would also mean transiently holding ~1 GB on a 25 GB disk. Both problems disappear by
moving the work client-side.

Reading, by contrast, is cheap: a binary search over a sorted range table plus a few string reads,
microseconds per frame, well under a millisecond for a 100-frame crash across several images.

### 2.1 The `symbolic/` module

The symcache format becomes a contract between two separately tagged modules — `cli` writes it,
`server` reads it — so it needs exactly one definition. It lives in a fifth module,
`github.com/cafecito-games/observe/symbolic`, tagged `symbolic/vX.Y.Z`, matching the existing
four-module pattern:

```
symbolic/
  symcache/      format, reader, writer      (no DWARF, no I/O policy)
  machodwarf/    dSYM → symcache             (debug/macho + debug/dwarf)
  elfdwarf/      .so.debug → symcache        (debug/elf + debug/dwarf)
  pedwarf/       MinGW DLL/EXE + DWARF      (debug/pe + debug/dwarf)
  demangle/      Itanium C++ demangling
```

`sdk/go` is deliberately not the home: a debug-file format does not belong in the public
instrumentation SDK's API surface, and tying its versioning to SDK releases would be wrong.

`symcache` knows nothing of SQLite, S3 or projects — it reads and writes a file given a reader,
which is what makes it testable in isolation, as `server/internal/sketch/` is.

Adding DWARF parsing to `cli` is consistent with, not contrary to, `AGENTS.md`'s description of a
thin CLI: the constraint is that `cli` carries no SQLite, Huma or storage logic, and
`cli/internal/alertrules/` already parses and validates `alerts.yaml` entirely offline, as do
`charts/` and `qr/`.

### 2.2 Server-side packages

```
server/internal/difstore/     debug-file ingestion, debug-ID index, archive handoff
server/internal/symbolicate/  the enrichment stage's symbolicator
```

`difstore` owns where bytes live and how they are named. `symbolicate` owns resolving frames.
Neither parses DWARF.

---

## 3. Pipeline placement

`ComputeFingerprint` is called at `decode.go:413`, inside `DecodeEnvelope`, which runs
synchronously in the HTTP handler at `ingest.go:102` — the same `:8080` path carrying 20 Hz metric
traffic. Meanwhile `storage/writer.go:336` already treats `GroupID` as something it finalizes, and
the ingest response returns the event ID before grouping happens, so group assignment is already
permitted to be asynchronous.

**Symbolication and fingerprinting both move out of `DecodeEnvelope` into a new enrichment stage**
that runs in the writer goroutine, between queue consumption and persistence:

```
HTTP handler              writer goroutine
──────────────────        ───────────────────────────────────────────
decode (protocol)    →    enrich: symbolicate → fingerprint    →    persist
  frames, debug_meta        difstore lookup      group_id
  no group_id               symcache resolve
```

Rationale, in order of weight:

1. **The repair command needs this path anyway.** `observe events resymbolicate` re-runs
   symbolicate-then-fingerprint on a stored event, outside any envelope decode. Leaving that logic
   in `DecodeEnvelope` would force the repair path to reimplement it, and the two would drift. One
   extracted stage gives both callers one implementation. This argument holds even ignoring
   latency.
2. **DWARF-backed lookups stay off the shared ingest path.** A bad release means thousands of
   native crashes a minute, each wanting a symcache read, on a box also absorbing metrics. That
   belongs behind the queue.
3. **`protocol` stops doing grouping**, which its package documentation never claimed: it
   describes framing, scrubbing and decoding. Fingerprinting is domain policy.

The cost is a contained refactor across `decode.go`, `ingest.go`, `writer.go` and
`protocol_test.go`, and it relocates behavior documented in `SPEC.md`.

### 3.1 Degradation

Enrichment never fails an event. Every event persists with a `symbolication_status`:

| Status | Meaning |
|---|---|
| `not_applicable` | No native frames; nothing to do |
| `symbolicated` | Every image with in-app frames resolved |
| `partial` | Some images resolved, others had no matching debug file |
| `missing_symbols` | No matching debug file for any image |
| `failed` | A symcache was present but unreadable, or the budget was exceeded |

An event in `missing_symbols`, `partial` or `failed` is fingerprinted on whatever is available and
can be repaired later by status (§8).

---

## 4. The symcache format

Little-endian, fixed layout, no parsing on open, lookups by binary search over `pread` or mmap'd
bytes.

```
header       magic "OBSVSYMC", format_version uint32, debug_id [16]byte,
             arch uint16, object_kind uint8, counts, section offsets      (64 B)

ranges[]     sorted ascending by rel_addr; 16 B each
             { rel_addr uint32, leaf_func uint32, file uint32, line uint32 }

funcs[]      20 B each
             { name_off uint32, name_len uint32, parent uint32,
               call_file uint32, call_line uint32 }

files[]      { path_off uint32, path_len uint32 }                          (8 B)

strings      deduplicated UTF-8 blob, offset + length addressed
```

Addresses are **image-relative**, so `uint32` suffices and no rebasing is stored. `parent` is
`0xFFFFFFFF` for a non-inlined function. A terminator entry bounds the final range.

### 4.1 Lookup and inline expansion

The inline chain is a parent-pointer walk, which is what keeps the format compact.

1. Binary-search `ranges` for the greatest `rel_addr <= query`. That entry is the **innermost**
   frame: function `leaf_func`, position `file`/`line`.
2. For each successive outward frame, take `funcs[cur].parent` as the function and
   `funcs[cur].call_file` / `call_line` as the position — because the call-site attributes recorded
   on an inlined function describe where its *parent* was executing.
3. Stop when `parent` is `0xFFFFFFFF`.

One array walk yields the whole chain.

### 4.2 Names

C++ names are demangled in the CLI at build time and deduplicated into the string blob, so the
server performs no name processing. Swift symbols stay mangled (§1, Non-Goals).

### 4.3 Versioning

`format_version` in the header, mirrored by `symcache_version` in `debug_files`. A format change
does not require re-uploading debug files: `observe difs rebuild` fetches the archived original
via a presigned GET, rebuilds client-side, and re-uploads. This is the specific reason originals
are archived rather than discarded.

---

## 5. Building the symcache

### 5.1 Mach-O (iOS dSYM)

`debug/macho`, including `NewFatFile` to select the `arm64` slice of a universal binary. The DWARF
lives in `<bundle>.dSYM/Contents/Resources/DWARF/<name>`; `(*File).DWARF()` handles the
`__debug_*` sections. The debug ID is `LC_UUID` directly.

### 5.2 ELF (Android `.so.debug`)

`debug/elf` plus `(*File).DWARF()`. The debug ID comes from `.note.gnu.build-id`, and
**`debug/elf` has no note-section helper** — the `SHT_NOTE` section must be parsed by hand (name
`GNU`, type `NT_GNU_BUILD_ID` = 3). Per Sentry's convention the first 16 bytes of the build ID are
then read as a UUID with the first three fields little-endian. Getting that byte order wrong
matches nothing, silently; it must be verified against a real `sentry-native` event's
`debug_meta.images` during implementation rather than assumed from this document.

The stripped `.so` plus separate `.so.debug` pairing that `uzir/client/.gpm-state.toml` already
produces must be accepted as a unit, since both carry the same build ID.

### 5.3 PE (Windows AMD64 MinGW)

A full `.dll` or `.exe` and a stripped image with its `<image>.debug` sibling each yield one
target. MinGW `objcopy --only-keep-debug` produces another PE32+ file. Check both `MZ` and
`PE\0\0`, then read the CodeView record through the debug directory. Require a nonzero RSDS
GUID. Its first three fields are little-endian and its final eight bytes stay in order. The
[SDK probe](https://github.com/cafecito-games/observe-sdk-godot/issues/53) observed
`6fa1c193 e714 15c9 0fe1a57c06313b3d` as `93c1a16f-14e7-c915-0fe1-a57c06313b3d`. The age
and PDB path do not participate in identity.

Resolve each file's RVAs and raw offsets independently. A pair must agree on GUID,
architecture and preferred image base. File offsets and `SizeOfImage` can change during
stripping. Reject ambiguous companions, invalid records and missing DWARF with a file error.
Use `debug/pe` to resolve long COFF section names and read the uncompressed DWARF produced
by MinGW. Pass the absolute addresses and `OptionalHeader64.ImageBase` to `dwarfbuild`,
which subtracts the base once.
The existing symcache layout records kind `pe` (3) and architecture `amd64`.
DIF upload and list metadata use the MinGW spelling `x86_64` for this architecture.
When a stripped image has a `.gnu_debuglink`, the CLI checks the companion basename and
CRC before upload. A PE cache resolves only images with type `pe` and the same UUID.

### 5.4 Inline expansion

Per compile unit: iterate DIEs, recording `DW_TAG_subprogram` entries with `DW_AT_low_pc`. For each
nested `DW_TAG_inlined_subroutine`, follow `DW_AT_abstract_origin` for the name (and
`DW_AT_specification` where needed), read its ranges, and record `DW_AT_call_file` and
`DW_AT_call_line`. Positions come from a `dwarf.LineReader` per unit.

Processing is per compile unit so peak memory stays bounded by the largest unit rather than the
whole file. Range entries accumulate and are sorted once at the end; on a CI runner this is
acceptable in memory, and if a real Godot build proves otherwise the accumulation spills to a temp
file and sorts externally.

---

## 6. Resolving frames at ingest

### 6.1 Widening the decoder

`protocol.StackFrame` and `extractFrames` currently discard every join key this feature needs.
Both grow:

| Field | Source | Needed for |
|---|---|---|
| `InstructionAddr` | `frame.instruction_addr` | address lookup |
| `AddrMode` | `frame.addr_mode` | `rel:<n>` vs absolute addressing |
| `Package` | `frame.package` | image attribution, `in_app` heuristics |
| `LineNumber` | `frame.lineno` | display; already carried by `model.DiagnosticStackFrame` |
| `ColumnNumber` | `frame.colno` | display; already carried by `model.DiagnosticStackFrame` |
| `SymbolAddr` | `frame.symbol_addr` | diagnostics |

`debug_meta.images` is not parsed at all today and must be: `type`, `debug_id`, `code_id`,
`image_addr`, `image_size`.

### 6.2 Address resolution

Both addressing modes are supported. With `addr_mode: "rel:<image_index>"` the address is already
image-relative; otherwise the containing image is found by `[image_addr, image_addr + image_size)`
and `image_addr` is subtracted.

### 6.3 Return-address adjustment

**For every frame except the innermost, `instruction_addr` is a return address** — it points to
the instruction *after* the call. Looking it up unadjusted attributes the frame to the following
statement and, with inlining, frequently to an entirely wrong inline chain. Non-leaf frames must
have 1 subtracted before lookup.

This is the single most common symbolication bug and it produces plausible-looking wrong answers,
so it gets a dedicated test (§10).

### 6.4 Output

Resolved frames follow Sentry's convention: the original value is preserved in `raw_function` and
the resolved `function`, `filename`, `abs_path`, `lineno` are filled in. One inline level produces
one frame. The raw event payload in `events.payload_zstd` is **not** overwritten, honoring
`SPEC.md`'s commitment that raw stack traces remain intact and downloadable.

---

## 7. Fingerprinting on resolved frames

This is the point of the feature, and the two traps below would each silently undo it.

### 7.1 Build-path normalization

After symbolication, `filename` is a DWARF path such as
`/Users/runner/work/godot-ext/scene/main/node.cpp`, which differs between CI runners and
workstations. Feeding it raw to `computeDefaultComponents` would re-fragment grouping — the exact
failure being fixed. Paths are normalized before reaching the fingerprint: strip `DW_AT_comp_dir`,
falling back to the basename.

Line numbers stay **out** of the fingerprint, as they already are. Including them would regroup
every issue on every commit.

### 7.2 Frame selection

`topInAppFrame` cannot be trusted for native frames. The topmost frames of a crash are
`__pthread_kill`, `abort` and `__cxa_throw` in system images for which no symbols will ever exist.
Mostly those stay empty and the existing fallback skips them, landing on the first Godot or uzir
frame — the desired behavior, emerging for free.

But sentry-cocoa sometimes fills `function` from `dladdr` for public system symbols, which makes
`frameIsEmpty` false and would group **every** native crash under `abort`. So frame selection
takes an explicit preference order:

1. Topmost in-app frame that this pipeline resolved
2. Topmost frame that this pipeline resolved
3. Today's behavior (topmost in-app non-empty, then topmost non-empty)

### 7.3 Dependence on a non-goal

§7.2 relies on system frames *not* resolving. Were Apple or Android system symbols added later
(§1, Non-Goals), `abort` would resolve and tier 2 would select it. Any such addition must revisit
frame selection.

---

## 8. Storage, retention and repair

### 8.1 `meta.db`

Debug files are release-scoped, not time-scoped, so they do not belong in daily partitions:

```sql
CREATE TABLE debug_files (
    debug_id          TEXT PRIMARY KEY,   -- normalized lowercase UUID
    project_id        TEXT NOT NULL,
    code_id           TEXT NOT NULL DEFAULT '',
    object_kind       TEXT NOT NULL,      -- macho | elf | pe
    arch              TEXT NOT NULL,
    object_name       TEXT NOT NULL,
    original_size     INTEGER NOT NULL,
    original_sha256   TEXT NOT NULL,
    symcache_rel_path TEXT NOT NULL,
    symcache_bytes    INTEGER NOT NULL,
    symcache_version  INTEGER NOT NULL,
    archive_key       TEXT NOT NULL DEFAULT '',
    uploaded_at_ns    INTEGER NOT NULL
);
CREATE INDEX idx_debug_files_project ON debug_files(project_id, uploaded_at_ns DESC);
```

`debug_id` is the global primary key, not per project: a debug ID *is* a content identity, and two
projects uploading the same Godot build should share one symcache rather than storing it twice on a
25 GB disk.

### 8.2 Archive

`archive.Archiver` (`server/internal/archive/s3.go:34`) grows **presigned URL issuance only** —
`PresignPutDebugFile` and `PresignGetDebugFile` — alongside the existing partition and attachment
methods. `archive/s3.go:306` already implements SigV4 signing, so this is a small addition to
existing code rather than new machinery.

It deliberately does **not** grow `UploadDebugFile` or `DownloadDebugFile`. The CLI transfers
originals directly to and from object storage, so the server has no code path that handles an
original's bytes at all. Adding those methods would create one.

### 8.3 Retention

Symcaches are pruned by release age alongside the existing retention pass. Archived originals
follow the archive bucket's own lifecycle.

**This is the one number in the design that is assumed rather than known.** A symcache keeps
function names, file names, line ranges and the inline tree and discards types, variables and
location lists — the bulk of DWARF. Sentry's equivalent typically lands at 5–20% of source DWARF
size, implying tens to low hundreds of megabytes per image and two or three images per release.
That is comfortable on 25 GB with pruning. **Measure a real Godot build with `debug_symbols=yes`
before implementing retention**: if a dSYM yields a 400 MB symcache, §8.3 needs rethinking first.

### 8.4 Repair

Symbolication happens at ingest, so an event that arrives before its symbols is fingerprinted on
nothing useful. Repair is explicit, operator-invoked and bounded:

```
observe events resymbolicate --release X
```

It re-runs the §3 enrichment stage against stored events whose `symbolication_status` is
`missing_symbols`, `partial` or `failed`, and re-fingerprints only those. Events already
`symbolicated` are untouched.

Re-fingerprinting does reassign `group_id` for the events it touches, with the same consequences a
reprocessing engine would have: `issue_groups` rows are created or left empty, `new_issue` alerts
may have already fired on a group that is now abandoned, and a GitHub issue link from #160 may
point at one. What is avoided is doing this *automatically, for every event, on every ingest* —
which is the design in option B of the timing decision and the reason it was rejected. Here the
blast radius is one operator command over one release's pending events, run knowingly after a late
symbol upload.

The command reports how many events moved and which groups were abandoned, so the operator can
reconcile GitHub links by hand. Automating that reconciliation is out of scope.

---

## 9. Grouping migration

Changing the fingerprint changes `group_id`. At the cutover, existing native issue groups do not
match newly computed ones, so historical native issues are orphaned and new ones appear alongside.

This is accepted rather than mitigated. The groups being orphaned are the degenerate
one-group-per-signal buckets described in §1; they carry no information worth preserving. No
migration runs, and `observe events resymbolicate` is not a migration tool — it repairs
individually mis-symbolicated events, not a format change.

Operators upgrading a live deployment with native clients should expect a one-time discontinuity in
native issue history.

---

## 10. Testing

Layered to match the module split.

**`symbolic/`** — the real correctness tests, needing no server:

- Golden-file tests over small fixture binaries compiled with known inlining, asserting exact
  function, file, line and inline chain per address, for Mach-O, ELF and PE.
- A dedicated return-address-adjustment case (§6.3): an address immediately following a call must
  resolve to the call, not the following statement.
- Build-ID and `LC_UUID` extraction, including ELF byte order (§5.2).
- Symcache round-trip and format-version rejection.
- Split ELF and PE pairing, including mismatched IDs and invalid PE directory offsets.

**`server/internal/symbolicate/`** — table tests over synthetic events plus hand-built symcaches,
asserting resolved output and `symbolication_status` on every degradation path in §3.1, including
an unreadable symcache and an event whose `debug_meta` names an image with no uploaded file.

**`server/internal/protocol/`** — the actual acceptance criterion for the feature:

- Two events from different builds of the same bug share a `group_id`.
- Two distinct bugs inlined into the same enclosing function do not.
- A crash whose topmost resolvable frame is `abort` does not group with unrelated crashes (§7.2).
- Build-path differences between runners do not change `group_id` (§7.1).

**`server/internal/sdkintegration/`** — black-box round trip against a live server: upload a
fixture debug file, ingest an event with matching `debug_meta`, assert resolved frames come back
from the Query API and appear in the diagnostic bundle.

`server/internal/diagnostics/collector.go:481` reads frames from the raw payload, so resolved
frames flow into the agent-ready bundles and GitHub issue filing without further work — and that
is where they are most valuable.

---

## 11. Deferred work

- **JavaScript source maps.** Its own spec. The open question is debug IDs: they must be injected
  at build time by a bundler plugin, and declining `@sentry/vite-plugin` means either writing a
  small Vite plugin in `uzir` that injects IDs and posts to Observe, or falling back to legacy
  `release` + `dist` + URL matching with all its normalization fragility. The `difstore` schema and
  upload endpoint are designed to accept artifact bundles keyed by `debug_id` without migration.
- **`sentry-cli` protocol compatibility.** Implementing chunked upload plus assemble would let
  `@sentry/vite-plugin`, `sentry-fastlane-plugin` and `sentry-android-gradle-plugin` work
  unmodified. It is a second front door onto the same store, addable without changing the engine.
- **Desktop minidumps.** Clients that send minidumps would need a parser and stackwalker.
  MinGW symbol files serve clients that already supply the frames.
- **System symbol sources.** See §7.3 before adding.

---

## 12. Open questions

1. **Symcache size against a real Godot build** (§8.3). Must be measured before retention is
   implemented.
2. **ELF debug-ID byte order** (§5.2). Must be verified against a real `sentry-native` event
   rather than taken from this document.
3. **`in_app` for Android native frames.** Whether `sentry-native` sets it at all determines
   whether §7.2's tier 1 ever fires on Android, or whether tier 2 carries that platform.
4. **Godot engine symbols.** Symbolicating engine frames — most of a typical native stack —
   requires `cafecito-games/godot-ext` templates built with `debug_symbols=yes
   separate_debug_symbols=yes` and those artifacts uploaded. That is a change in `uzir`'s build
   pipeline, not in Observe, but without it only uzir's own `.so` and dylib frames resolve.
