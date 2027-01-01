# Concierge precision and release checks

The contact concierge runs locally without an AI provider. Its matching tables are immutable and pre-normalized; request text is bounded. Changes preserve the existing directory and managed booking engines. Auto intent stays auto when a guest refines the question, with explicit override still supported. Local vocabulary includes common Nigerian Pidgin, payment complaints and owner/job expressions. Budget shorthand is parsed without interpreting an occupant count as a price. Search locations use full normalized tokens and distances from approximate visitor coordinates are explicitly approximate. Directory entries remain contact-to-confirm; no verification status is promoted by this change.

## Release gates

- Complete CI on the exact updated head and check mergeability with main.
- Confirm the human contact form still delivers explicit messages and no inquiry body or GPS location is logged as a lead by the assistant.
- Evaluate representative, independently labelled Nigerian enquiries, including ambiguous place names, spelling variations, mixed intent, and negated facilities. Report per-intent precision/recall and abstention rather than a synthetic 99% claim.
- Audit map and phone evidence separately: sampled properties, source permission, freshness, verification outcome, unknown values and correction workflow. Do not label an unverified phone or pin as verified.
- Verify staging/live behavior on mobile, slow connections and JavaScript-disabled fallback. Measure CPU, memory and p95 latency on a small server; no new dependencies are introduced here.

The production accuracy, contact data correctness and performance targets are not established by source-level tests alone.
