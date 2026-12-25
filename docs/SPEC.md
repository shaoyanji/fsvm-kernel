# FSVM kernel spec (summary)

This package implements the core state machine from
[fibtransponder](https://github.com/shaoyanji/fibtransponder) `docs/SPEC.md`:
bounded O(1)-per-bit ingestion with retrospective dilation on adjacency `11`,
sparse zero-run markers at powers of two >= 8, and a 64-bit state sketch
(v1 XOR-fold with odd window multiplier; v2 rotate-add mixer with odd multiplier).

## Not claimed
- The sketch is not a universal or cryptographic hash and has no collision bound.
- ~1.5% of random streams of length 1..200 collide (observed in fibtransponder).
- Pure-XOR folding is parity-limited on all-zero streams.
- Width thresholds are nested; width is not an independent detector axis.
- No tokenizer/transformer replacement or semantic identity claim.
