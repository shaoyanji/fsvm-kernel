# Architecture

```
main.go / cli.go   CLI dispatch: ingest, bits, stream, xs, serve, explain
xs.go              read-only xs client (GET / and GET /cas/{hash})
mcp.go             MCP server (JSON-RPC 2.0 over HTTP POST)
fsvm/state.go      kernel: State (96 bytes), Ingest, sketch v1/v2
fsvm/bagua.go      trigram table, tags, oracle byte, fan-in, Summary
```

Only the Go standard library is used. The `fsvm` package has no I/O and is
importable on its own: `github.com/shaoyanji/fsvm-kernel/fsvm`.

## State

`fsvm.State` is exactly 96 bytes (`TestStateSize`). `fsvm-kernel explain`
prints the field offsets.

## Ingest (per bit, O(1), allocation-free)

1. `BitsProcessed++`.
2. Bit 1: extend the 1-run. If the previous bit was 1 and the run is longer
   than `Width`, then `R++`, `Dilations++` and emit `DILATE`. Reset `ZeroRun`
   and the marker threshold to 8.
3. Bit 0: reset the 1-run, `ZeroRun++`. When `ZeroRun` equals the threshold
   (8, 16, 32, ...) emit `MARKER(k)` and double the threshold.
4. Shift the bit into the 6-bit window `W`.
5. Fold the bit into the sketch and record `SketchDelta` (Hamming distance
   between the old and new sketch).

Bytes are ingested MSB-first. `Width` thresholds are nested: a larger width
detects a subset of the dilations of a smaller one.

## Sketch

- **v1**: `sk ^= seed(bit) ^ SaltA ^ W*MulA`. `MulA` defaults to
  `0x9E3779B97F4A7C15`.
- **v2**: `sk = RotateLeft64(sk*MulA + t, 1 + W%63)`, where `t` folds the bit
  seed, `W*MulB`, `ZeroRun`, `R` and the salts.
- Even multipliers are rejected with `ErrEvenMultiplier`.

### Not claimed

- Not a universal or cryptographic hash.
- The fibtransponder spec reports about 1.5% random collisions; this repo has
  not re-measured that figure.
- Pure XOR is parity-limited on all-zero input: v1 takes only two values there
  (`TestSketchV1AllZeroParityLimited`).
- Width thresholds are nested, not independent.
- No semantic identity claim.

## Bagua annotation

| Event | Tag |
| --- | --- |
| DILATE | `[bagua:zhen:100:4:policy-boundary:act]` |
| MARKER | `[bagua:li:101:5:evidenced-policy:ground]` |
| stream end | `[bagua:kun:000:0:ungrounded-prose:eof]` |

The summary has a `tag` (stream end, kun) and a `bagua` object. These choices
are this implementation's, since the spec leaves them open:

- `trigram` is the posture by fan-in precedence: zhen if any dilation, else li
  if any marker, else kun.
- `evidence_rank` is 0 (tier `eval`) once any bit was processed, and 1 (tier
  `none`) for an empty state.
- `holds` is `State.Valid()`. `pareto_parity` is true while
  `Dilations + Markers <= BitsProcessed`.
- `byte = code + evidence_rank*8 + parity*64 + holds*128`. The example JSON in
  SPEC.md shows `byte:5` with both flags true, which contradicts that formula;
  the formula is implemented.

`fsvm.Fanin` implements the precedence `gen > xun > kan > dui > zhen > li >
qian > kun`. The guard rules (for example qian requires a prior li or dui) are
for external validators and are not enforced by the kernel.
