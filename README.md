# fsvm-kernel

![banner](assets/banner.png)


**The FSVM kernel model as a small deterministic Go library.**

[![Go](https://img.shields.io/badge/Go-1.23+-00ADD8?logo=go)](https://go.dev/)
[![CI](https://github.com/shaoyanji/fsvm-kernel/actions/workflows/ci.yml/badge.svg)](https://github.com/shaoyanji/fsvm-kernel/actions/workflows/ci.yml)
[![Pages](https://github.com/shaoyanji/fsvm-kernel/actions/workflows/pages.yml/badge.svg)](https://github.com/shaoyanji/fsvm-kernel/actions/workflows/pages.yml)
[![demo](https://img.shields.io/badge/demo-GitHub%20Pages-58a6ff)](https://shaoyanji.github.io/fsvm-kernel/)
[![spec](https://img.shields.io/badge/spec-SPEC.md-blue)](SPEC.md)

FSVM bounded-state stream kernel (dilation, markers, sketch) with xs ingestion.
`fsvm-kernel` ingests bits from files, text, stdin or an xs store, and can
serve the kernel as an MCP tool server. It uses only the Go standard library.

## Quick start

```bash
go vet ./... && go test ./... -count=1
go run . bits --text hi --json --sketch v2
printf '0000000011' | go run . stream
go run . ingest data.bin --width 2
go run . xs unix:./store/sock --topic 'prefix.*' --limit 100
go run . serve --addr 127.0.0.1:8111
go run . explain
```

The kernel is also a library: `github.com/shaoyanji/fsvm-kernel/fsvm`.

See [`docs/ARCHITECTURE.md`](docs/ARCHITECTURE.md) and [`docs/ENDPOINTS.md`](docs/ENDPOINTS.md), [`SPEC.md`](SPEC.md) for the
reviewed build spec, and the [live demo](https://shaoyanji.github.io/fsvm-kernel/).

## Not claimed

The sketch is not a universal or cryptographic hash, and it makes no semantic
identity claim. See [`docs/ARCHITECTURE.md`](docs/ARCHITECTURE.md).

## Bagua epistemics

Every record/report this project emits can carry the canonical tag
`[bagua:<trigram>:<bits>:<code>:<meaning>:<act>]` and JSON `bagua` object.
The oracle byte follows nixconfig `flake/bagua.nix`:
`byte = code + evidence_rank*8 + pareto_parity*64 + holds*128`.
See [`docs/TAGS.md`](docs/TAGS.md) or `bagua-grep legend` in the fleet.

| Glyph | Name | Bits | Meaning | Act |
| --- | --- | --- | --- | --- |
| ☰ | qian | 111 | full-triad-oracle | synthesize |
| ☱ | dui | 110 | structural-policy | validate |
| ☲ | li | 101 | evidenced-policy | ground |
| ☳ | zhen | 100 | policy-boundary | act |
| ☴ | xun | 011 | typed-claim | tension |
| ☵ | kan | 010 | ontology-only | uncertainty |
| ☶ | gen | 001 | epistemic-only | halt |
| ☷ | kun | 000 | ungrounded-prose | eof |

## License

MIT
