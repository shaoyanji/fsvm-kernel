# Endpoints

## xs ingestion (client)

`fsvm-kernel xs ADDR --topic GLOB [--limit N] [--width N] [--sketch v1|v2] [--json]`

`ADDR` forms: `unix:/path`, a filesystem path (`/run/xs/sock`, `./store/sock`,
or anything ending in `sock`), `host:port`, or `http(s)://host:port`.

The command is read-only. It issues only `GET /?topic=GLOB[&limit=N]` (NDJSON)
and `GET /cas/{hash}`. For each frame:

1. `meta.text` (a string) is ingested as UTF-8 bytes.
2. Otherwise, if `hash` is set, `GET /cas/{hash}` is ingested.
3. Otherwise the frame is skipped, with a note on stderr. A failed CAS fetch
   and `xs.lagged` frames are also skipped with a note.

The output reports `frames`, `ingested`, `skipped` and the kernel summary. The
topic glob is checked against the xs topic rules (`[A-Za-z_][A-Za-z0-9_.-]*`,
max 255 bytes, no `..`, no trailing dot; `*`, `prefix.*` and comma lists).
The client does not use `follow`, so it reads the frames present and exits.

## MCP server

`fsvm-kernel serve [--addr 127.0.0.1:8111]` serves JSON-RPC 2.0 over HTTP
`POST` at `/mcp` (and `/`). Notifications get `202`. Other HTTP methods get
`405`. There is no authentication, so keep the default loopback address.

Methods: `initialize`, `ping`, `tools/list`, `tools/call`.

| Tool | Arguments | Result |
| --- | --- | --- |
| `fsvm_ingest` | `bits` or `text` (exactly one), `width`, `sketch`, `append` | summary JSON |
| `fsvm_state` | none | summary JSON |
| `fsvm_sketch` | none | `{sketch, sketch_mode, sketch_delta, bits_processed}` |

`fsvm_ingest` starts a fresh state unless `append` is true. The server keeps a
single shared state. Input is limited to 1 MiB per call. Tool failures return
`isError: true`.

```bash
curl -s 127.0.0.1:8111/mcp -d '{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"fsvm_ingest","arguments":{"bits":"0000000011"}}}'
```
