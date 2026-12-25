# Bagua mapping

| FSVM event | Trigram | Tag |
| --- | --- | --- |
| DILATE | ☳ zhen | `[bagua:zhen:100:4:policy-boundary:act]` |
| MARKER | ☲ li | `[bagua:li:101:5:evidenced-policy:ground]` |
| stream idle | (none) | no claim emitted |
| stream end | ☷ kun (out-of-band only) | `[bagua:kun:000:0:ungrounded-prose:eof]` |

Summary `bagua.byte = code + evidence_rank*8 + pareto_parity*64 + holds*128`.
