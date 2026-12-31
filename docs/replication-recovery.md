# Recovery of a running hotel PC after a VPS copy interruption

The edge remains authoritative for its local operations. On startup, and after
a rejected upload, invalid acknowledgement or lost response, the sender reads
the cloud's committed change position before retrying. It does not need a
process restart. Local history is replayed only when the retained change log
covers that position. The cloud still applies changes in sequence and ignores
already committed prefixes.

If the VPS is ahead of the local machine, its position is invalid, an old local
backup marker conflicts, or the needed history has been compacted, the sender
stops and reports synchronization blocked. A successful poll does not erase
that warning; the hotel can continue local work. Restore a verified newer VPS
backup or follow the documented recovery process with support. Do not delete
or overwrite the authoritative hotel database or its WAL.

Healthy idle hotels make no additional state request. After a failed send,
checkpoint refresh is paced by the existing five-second retry interval;
connection failures use jittered backoff, and unsafe positions use the existing
five-minute recheck. Compaction uses a freshly confirmed checkpoint.

The new tests use synthetic hotel databases and a loopback HTTP server:
`TestRunningPushRecoversAfterCloudRollback` exercises the actual replica apply
path after an already-running edge sees a stale VPS;
`TestPushCursorRejectsUnsafeCheckpoint` covers a cloud ahead of the edge,
a checkpoint older than the compaction boundary, invalid/missing checkpoints,
recovery at a valid position, and the existing local backup guard.

Limitations: detection of a restored idle copy occurs when the next pending
upload is rejected, rather than through additional idle polling. The patch does
not authorize automatic restoration or establish a production RPO/RTO.
No live backup, real power cut or production data is used.
