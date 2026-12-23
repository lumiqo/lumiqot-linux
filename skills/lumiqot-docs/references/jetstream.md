# JetStream subscriptions

## Connection and subjects

Manager operates JetStream on loopback at `nats://127.0.0.1:4222`. The standard stream is `LUMIQO_EVENTS`, covering `lumiqo.events.>`, with file storage and LimitsPolicy. Initial retention limits are 30 days and 1 GiB; inspect the running stream for its actual limits. Setup and services use `NATS_URL` and `NATS_TOKEN`. For manual CLI access, follow Manager's procedure to load `/etc/lumiqo/nats/clients/<uid>.env` and use `nats --no-context`. The shared token has broad permissions within the account; consumer names do not create authorization boundaries. See [Manager NATS configuration](https://github.com/lumiqo/lumiqo-manager#nats-event-bus).

To run a local command on an event, use [Event hooks](hooks.md) instead of writing a subscriber.

Worker publishes issue events under `lumiqo.events.issue.` (`started`, `session_started`, `session_finished`, `turn_finished`, `completed`, `stopped`, `abandoned`, `failed`) and repository events under `lumiqo.events.repository.` (`added`, `renamed`, `default_branch_changed`, `removed`, `pushed`). The v1 JSON envelope of issue events contains `version`, `event_id`, `type`, `timestamp`, `provider`, `repository`, `issue_number`, `job_id`, `turn`, `attempt`, and `status`, with optional `commits`, `artifact_type`, and `artifact_commit`. Validate version, type, and required fields; match the provider, Worker's repository identifier, and issue number against the ledger. Ignore unknown fields.

`completed` indicates successful Worker completion, including answers without changes. `artifact_type` is fixed at initial acceptance and is shared by all issue events. It is omitted for untyped issues and older events. Subscribers must tolerate omission; tasks waiting for typed output proceed to artifact validation only when the type matches the submission record. For successful typed output with an identifiable source, `artifact_commit` contains the primary `+local` repository's `repository`, `branch`, and published `sha`. Validate the [published commit and artifacts](issues-and-artifacts.md#read-from-a-published-commit), including the expected companion, branch, output files, and successful scan, before downstream processing. A held or manually closed issue does not establish completion. Authorized issues trigger AI execution; JetStream announces committed state transitions. See [Worker event specification and runnable Node.js subscriber](https://github.com/lumiqo/lumiqo-worker/blob/main/docs/ISSUE_EVENTS.md).

`failed` means Worker has abandoned processing. Do not infer quota state or a specific cause from this event. Releasing a lock while waiting or retrying does not justify a failure event. The SDK persists failure and raises `IssueFailed` when awaiting that issue. If the caller does not catch it, the root waits for a new Worker event for the same issue. Compare `turn`, then `attempt`; delayed events from older attempts or a late started event from the same attempt must not roll back finalized state. A completed event after recovery of the same attempt still requires artifact validation before marking success.

## Consumer creation and execution

Run this argument array against an isolated broker with connection environment variables configured and the stream already created:

```python
import subprocess

subprocess.run(
    ["nats", "--no-context", "consumer", "add", "LUMIQO_EVENTS",
     "report-w4-test-issues", "--filter", "lumiqo.events.issue.*",
     "--pull", "--deliver=all", "--ack=explicit", "--defaults"],
    check=True, timeout=15,
)
```

In production, use a stable name containing environment, instance ID, and purpose. Create the consumer once and bind to the same name after restart. Check the existing consumer's filter and acknowledgment policy. Independent instances that each need every notification use different names. Tests use a separate loopback broker, store, and credentials, leaving production issues, consumers, and acknowledgment positions untouched.

- Use durable pull consumers with explicit acknowledgment, small batches, and deadlines. Before acknowledging, save `event_id` and the processing result in one database transaction under `LUMIQOT_WORKFLOW_STATE_DIR`. Acknowledge already processed events without repeating effects. Manage external effects through a persistent outbox and idempotency keys. Reconcile the ledger and API when the outcome of an issue POST is unknown. Expect repeated and reordered deliveries. Recovery may produce a completed event for the same `job_id`, so do not deduplicate solely by job ID. Give aggregation submission intents stable task keys independent of event IDs.
- Set `AckWait` for normal processing duration. Leave unfinished work unacknowledged and resume from saved state on redelivery. Persist diagnostics and quarantine permanent validation failures instead of repeatedly starting the same AI work.
- Handle broker shutdown, initial connection failure, and reconnection. Use bounded pulls and capped backoff for transient failures. Restart with the same durable consumer and database. On SIGTERM, stop new pulls, finish in-flight transactions within a deadline, acknowledge only committed processing, and close the connection and database. Return a failure exit code to systemd on abnormal termination.
- Outages exceeding stream retention or capacity, or loss of a consumer, may make unprocessed events unreplayable. Compare the first stream sequence with saved progress and consumer state. Reconcile unresolved tasks using the persistent ledger, issue API, Worker state available to authorized operators, and verified Git refs and SHAs. Do not infer successful Worker completion from issue closure alone; wait for human review when a row cannot be resolved.

See [JetStream pull consumers](https://docs.nats.io/learn/jetstream/pull-consumers). Manager is authoritative for connection and retention settings; Worker is authoritative for subjects and envelopes. When running Worker's Node.js example as a service, set its fixed consumer name and database path for the instance and implement shutdown, reconnection, and reconciliation as described above.
