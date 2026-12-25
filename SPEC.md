# fsvm-kernel — build spec (v3, reviewed 3x)

Status: reviewed v1 (scope), v2 (endpoints/guards/acceptance tightened), v3
(acceptance vs non-goals verified against the repo-readiness contract).
Build target: autonomous Kiro cloud session on `shaoyanji/fsvm-kernel`.

## Goal
A dependency-free Go package + CLI implementing the FSVM (Fibonacci-radix
streaming state machine) kernel described by `shaoyanji/fibtransponder`
`docs/SPEC.md`, and making it usable as a fleet orchestration sensor over xs.

## Kernel semantics (port faithfully from fibtransponder SPEC)
- State footprint 96 bytes on 64-bit; fields: `R uint32` (dilation exponent),
  `W uint16`/6-bit hexagram window, `LastBit uint8`, `ZeroRun uint64`,
  `Sketch uint64`, `SketchDelta uint8`, `BitsProcessed uint64`, counters
  `Dilations, Markers uint64`, `Width uint8`, optional salts.
- Ingest one bit in O(1): if `LastBit==1 && bit==1` -> DILATE: `R++`, emit
  `DILATE`; update zero-run (reset on 1, increment on 0); `MARKER(k)` when
  ZeroRun crosses a sparse threshold (default powers of two >= 8: 8,16,32,...);
  update window W and sketch.
- Sketch v1: XOR fold of per-bit seed plus window term with odd multiplier
  `0x9E3779B97F4A7C15` (required — without it only 256 distinct values).
- Sketch v2: `mixSketch(sk,a,b,r) = RotateLeft64(sk*a + b, r)` with odd `a`;
  rich folding includes ZeroRun, R, seeds. Reject even multipliers.
- Document the NOT CLAIMED section: not a universal/crypto hash; ~1.5% random
  collision observed; pure-XOR is parity-limited on all-zero input; width
  thresholds are nested (width >= tests longer 1-runs); no semantic identity claim.

## Bagua mapping for events
- DILATE -> `[bagua:zhen:100:4:policy-boundary:act]` (event boundary)
- MARKER -> `[bagua:li:101:5:evidenced-policy:ground]` (evidence marker)
- idle/no event -> `[bagua:kun:000:0:ungrounded-prose:eof]` only for stream end
- summary carries `bagua` object with `byte = code + evidence_rank*8 + parity*64 + holds*128`
  where evidence_rank derives from state counters (0 when BitsProcessed>0).

## CLI
    fsvm-kernel ingest [FILE...] [--width 1] [--sketch v1|v2] [--json]
    fsvm-kernel bits --text STRING      # ingest UTF-8 bits of a string
    fsvm-kernel xs ADDR --topic GLOB [--limit N]  # fetch frames via xs HTTP/CLI
                                               # and ingest their content bytes
    fsvm-kernel stream                  # read bits '0'/'1' from stdin
    fsvm-kernel serve [--addr 127.0.0.1:8111]  # MCP server, tools:
        fsvm_ingest {bits|text, width, sketch}, fsvm_state, fsvm_sketch
    fsvm-kernel explain                 # print state layout + event mapping
`xs` subcommand accepts the xs store address forms (unix socket, host:port,
http://), uses `GET /` with topic/limit, fetches content via fixture-local
assumption: if `meta.text` exists ingest it; otherwise fetch `GET /cas/{hash}`
when hash present, else skip with a clear note. (Read-only.)

## Tests
- `TestStateSize` (96 bytes), `TestDilation`, `TestZeroRunMarkers` (8,16,32),
  `TestSketchV1WindowMultiplier` (distinct sketches >> 256 over random streams),
  `TestSketchV2OddMultiplier` (even rejected; round-trip), `TestO1Bounded`
  (allocation-free ingest), Bagua mapping tests, MCP initialize/tools/list.


## Shared conventions (must be honored)

### Bagua epistemic annotation (bagua-greppable)
Every record, report, frame metadata and doc section MUST be taggable with the
canonical Bagua tag:

    [bagua:<trigram>:<bits>:<code>:<meaning>:<act>]

Examples: `[bagua:li:101:5:evidenced-policy:ground]`,
`[bagua:kan:010:2:ontology-only:uncertainty]`.
The JSON form is an object under key `bagua`:

    {"v":1,"trigram":"li","bits":"101","code":5,"meaning":"evidenced-policy",
     "act":"ground","evidence_tier":"eval","evidence_rank":0,
     "pareto_parity":true,"holds":true,"byte":5}

Trigram table (code = bit0 epistemics + bit1 ontology + bit2 policy):
| glyph | name | bits | code | meaning | act |
| --- | --- | --- | --- | --- | --- |
| ☰ | qian | 111 | 7 | full-triad-oracle | synthesize |
| ☱ | dui | 110 | 6 | structural-policy | validate |
| ☲ | li | 101 | 5 | evidenced-policy | ground |
| ☳ | zhen | 100 | 4 | policy-boundary | act |
| ☴ | xun | 011 | 3 | typed-claim | tension |
| ☵ | kan | 010 | 2 | ontology-only | uncertainty |
| ☶ | gen | 001 | 1 | epistemic-only | halt |
| ☷ | kun | 000 | 0 | ungrounded-prose | eof |

Oracle byte (from nixconfig flake/bagua.nix):
`byte = code + evidence_rank*8 + (pareto_parity ? 64 : 0) + (holds ? 128 : 0)`.

Guard rules used by any validator:
- qian (☰ synthesize) requires prior li or dui, and NO active kan or xun.
- xun (☴ tension) requires a typed blocker and blocks qian until cleared.
- kan (☵ uncertainty) requires an explicit gap, blocks qian and zhen (act)
  until cleared by li with proof or gen (halt).
- zhen (☳ act) requires li or a recorded dry-run, and is blocked by kan.
- gen (☶ halt) requires a stop reason.
- dui (☱ validate) requires a target reference.
- li (☲ ground) requires provenance (exact output, diff, sha or file:line).
- kun (☷ eof) is out-of-band transport only and is never a semantic claim.
- Fan-in precedence (defensive beats forward): gen > xun > kan > dui > zhen > li > qian > kun.
- A stale ref/HEAD downgrades the current posture to kan and forces dui.

### xs (cross.stream) endpoint contract (cablehead/xs)
The store HTTP API is exposed on a Unix socket (`./store/sock`) or TCP/iroh:
- `GET /` — cat stream. Query: `follow` (`true` or heartbeat ms), `new`, `after`,
  `from`, `limit`, `last`, `topic`, `with-timestamp`. NDJSON by default; SSE when
  `Accept: text/event-stream`. Topic globs: `prefix.*`, `*`, comma list.
- `POST /append/{topic}` — append frame body; optional `?ttl=forever|ephemeral|time:<ms>|last:<n>`;
  header `xs-meta: base64(JSON)`. Returns frame JSON.
- `POST /append-batch` — NDJSON lines `{topic,meta?,ttl?,hash?}`, max 1024 frames,
  all-or-nothing, commit together.
- `GET /{id}` — get one frame by SCRU128 id (404 when absent).
- `DELETE /{id}` — remove a frame (204); clients should refuse this in append-only modes.
- `GET /last[/{topic}]` — newest frame(s); `last=<n>` returns NDJSON.
- `POST /cas` — store content, returns content hash; `GET /cas/{hash}` — fetch raw content.
- `POST /gc`, `POST /import`, `POST /eval` (Nushell), `GET /version`.
Topics: `[A-Za-z_][A-Za-z0-9_.-]*`, max 255 bytes, no `..`, no trailing dot.
`xs.*` is runtime-owned (`xs.actor.*`, `xs.service.*`, `xs.action.*`, `xs.module.*`,
`xs.threshold`, `xs.pulse`, `xs.lagged`). Runtime-owned topics use the 9-event
lifecycle vocabulary (`create`, `active`, `term`, `fin.*`).
A follower that lags receives `xs.lagged` with `{skipped:N}`; resume with `after=<last id>`.

### Repo readiness contract
- README.md with badges, one-paragraph purpose, quickstart, docs links, demo link.
- docs/ with at least ARCHITECTURE.md and ENDPOINTS.md (or equivalent).
- site/index.html: self-contained static demo (no external JS/CDN), works on GitHub Pages.
- .github/workflows/ci.yml: language toolchain check (go vet ./... && go test ./... for Go).
- .github/workflows/pages.yml: deploy ./site to GitHub Pages.
- MIT LICENSE, .gitignore, Makefile is optional.
- No secrets, no personal hostnames hard-coded as required defaults.
- Do NOT run heavy builds locally on the fleet hosts; CI/cloud sandbox only.

## Build rules for Kiro
Implement the project completely against this SPEC.md. Keep the Go module
dependency-free (standard library only; YAML/JSON handled with JSON, or a tiny
hand parser — no external modules; `go.mod` with `go 1.23` is fine). Write unit
tests for all pure logic. Run `go vet ./...` and `go test ./...` inside the Kiro
cloud sandbox. Commit everything to `main` and push. Keep README/site accurate;
update them if implementation details differ. Do not add claims you did not test.
Report: files changed, commands run, test output summary.

