# xs ingestion endpoint

`fsvm-kernel xs ADDR --topic GLOB [--limit N]` reads `GET /` from an xs store
(Unix socket or TCP/HTTP), filters by topic, and ingests each frame's content
bytes (via `meta.text` or `GET /cas/{hash}`). The store is never modified.
Frame shape and read options follow the shared xs endpoint contract.
