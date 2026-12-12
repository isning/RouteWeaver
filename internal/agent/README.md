# Node-agent runtime and outbound driver

This package is the local runtime/application seam, separate from `internal/render`. Shared wire values and integrity helpers live in pure `internal/controlprotocol`; the HTTP API must not import agent execution code. It is not a production deployment approval. Its registry keys are open adapter IDs plus exact versions, not a two-value engine enum.

## Implemented behavior

- One private state directory per enrolled node/instance/epoch, exclusive process lock, fsynced atomic journal replacement and durable highest-accepted generation.
- Immutable desired payload binding: lower generations are rejected; same generation with a different payload conflicts. A successful retry returns the existing observation, never repeats activation. A failed attempt remains failed; retry with revised intent requires a new generation.
- Private staged artifact files, path/digest/size checks, native validation before switching an active symlink, and explicit desired versus observed identities. State returned to callers contains no artifact bytes.
- A single serialized mutation lane including restart recovery and policy restrictions. Unknown native completion prevents the next mutation until actual quiescence/identity can be observed. Restart does not optimistically replay a pending activation.
- A known **not-applied** failure can restore the uncommitted file pointer. A deployment rollback is a new generation with an explicitly selected old artifact and current authorization. Atomic file pointer replacement is not atomic process replacement or a distributed transaction.
- Bounded native command execution without a shell, clean environment, exact runtime-version checks, capped output, timeout and stable-handle cancellation. Native error output is not exposed because it can contain secrets.
- `PolicyLease` checks access permission, quota certainty, explicit validity duration and observed clock rollback. Accepted denials supersede old allowed leases. Unknown first activation is still restricted on expiry. Only the managed server adapters (`routeweaver/managed-xray` and `routeweaver/managed-sing-box`) are supported, adding the per-account enforcement path described below.
- A bounded durable meter outbox with explicit source/counter epoch, subject/route/policy/cycle attribution, decimal-string counters/sequences, digest-bound ordered ACK, restart replay and duplicate-last-ACK idempotency. It reports raw cumulative evidence, not quota debits. Limits: 128 pending batches, 1,000 samples/batch, 1 MiB/batch, 8 MiB total serialized outbox. Full queues reject collection rather than silently drop evidence.
- Concrete outbound HTTP transport: operator-supplied scoped bearer, node/epoch headers, verified TLS, redirects disabled, no ambient proxy, strict response decoding, 12 MiB body bound, finite context-aware backoff, idempotency keys for POSTs and meter receipt integrity checks. Literal loopback HTTP requires explicit test opt-in. No insecure-TLS mode exists.
- `RunDriver`: desired poll → reconcile → report; durable meter drain → exact ACK; independent lease timer unaffected by slow control-plane requests; bounded session by default or explicit continuous foreground mode, and cleanup on cancellation. Serialized bounded re-observation occurs before each outbound report and on the lease timer, including previously conformant runtimes. No network request happens merely by importing the package or starting the default fixture CLI.

## Exact native envelope

The checker paths are source-verified and executable versions are checked on every validation:

- `routeweaver/managed-xray@26.10.31-rw1`: `version`; `run -test -format json -config FILE` (and client compatibility checks against Xray 26.3.27 / 26.10.31). [Pinned source](https://github.com/XTLS/Xray-core/blob/d2758a023cd7f4174a5a5fa4ff66e487d4342ba0/main/run.go).
- `routeweaver/managed-sing-box@1.14.4-rw1`: `version -n`; `check -c FILE` (and client compatibility checks against sing-box 1.14.3 / 1.14.4). [Check implementation](https://github.com/SagerNet/sing-box/blob/7054cac5124465ffdb145870d7c01885566711b1/cmd/sing-box/cmd_check.go), [flags](https://github.com/SagerNet/sing-box/blob/7054cac5124465ffdb145870d7c01885566711b1/cmd/sing-box/cmd.go).

`NativeChecker` is validation-only. `ProcessSupervisor` is a separate explicit local opt-in: managed Xray `run -format json -config FILE`, managed sing-box `run -c FILE`. [sing-box run source](https://github.com/SagerNet/sing-box/blob/7054cac5124465ffdb145870d7c01885566711b1/cmd/sing-box/cmd_run.go).

The supervisor starts direct child processes from explicit trusted executables and staged files. It observes Linux boot ID, PID, start ticks, resolved executable and process-group identity. Stop opens a **pidfd before final identity verification**, then signals only that stable leader, not a reusable PID/group. Unknown descendants block reconciliation, including leader exit/cancellation during startup grace; a direct child exit does not establish group absence. No service manager, host route, TUN, firewall or cgroup is modified by the supervisor. The supplied native configuration must itself be trusted and appropriate for the execution environment; this is not an OS sandbox for arbitrary native files.

`Descriptor.NativeValidation` describes native checking separately from observation evidence:

- `local_fixture_only`: actual atomic local files, not a native core or network.
- `native_check_only`: exact core accepted syntax/construction; not applied.
- `owned_process_liveness`: the agent's owned process is alive at its verified identity; not proof of egress, throughput, per-account limits or correctness of arbitrary routing.

The package trusts an explicitly supplied binary path. `scripts/native-cores.sh` additionally verifies release-pinned executable SHA256s before labeling repository native tests passed.

## Managed account enforcement

`routeweaver/managed-xray@26.10.31-rw1` and `routeweaver/managed-sing-box@1.14.4-rw1` are the two managed server executables embedding unchanged pinned Xray and sing-box cores. See `runtimes/xray/README.md` (`MANAGED-XRAY.md` in the package) and `runtimes/sing-box/README.md` (`MANAGED-SING-BOX.md` in the package) for each core's supported listener protocols, transports, and destination policy.

The agent supplies inherited private pipes and exact immutable principal/route
bindings. The control plane transactionally admits account-global normalized IPs
and logical streams across entries, and reserves weighted quota before granting
absolute per-presence raw-byte ceilings. The runtime enforces those ceilings,
selective account revocation and a shared upload-plus-download rate bucket per
account × logical entry. Per-account leases last at most 30 seconds and renew at
most every 10 seconds; local monotonic expiry interrupts payload independently
of slow polling. Authority loss cannot create new grants or extend the last valid
lease/budget. This is bounded enforcement, not instantaneous global revocation.

The managed runtime emits binding-attributed cumulative counters with genuine
zero baselines and a final snapshot after quiescence. The agent durably spools
these through the existing exact-ACK meter outbox. Admission-budget counters are
observations, not a second quota debit. There is no per-byte native WAL: a crash
can leave unacknowledged bytes and unresolved reservations, which remain held
for explicit reconciliation rather than being automatically refunded. Provider
NIC/statement accounting remains separate from admitted user payload.

Real local CP → scoped agent → private pipes → native ingress/transit tests cover
published principals, TLS, shared finite quota, group-derived policy and TCP/mux
stream caps. Independent Store and child-process tests separately cover atomic
last-IP/last-stream/last-byte claims; these are not native traffic or exhaustive
multi-control-plane proofs. Exact reports are `GROUP-AND-CONNECTION-LIMITS-2026-10-19.md`,
`MIGRATION-RESERVATION-REVIEW-2026-10-19.md` and `integrated-8685726/README.md`, under
`docs/verification/` in the repository or `verification/` in the package. The
packaged quickstart links these records. No real VPS or sustained-load capacity
acceptance follows from them.

## Outbound wire contract

All requests bind one scope, derive the instance from that scope and carry `Authorization: Bearer …`, `X-RouteWeaver-Node` and `X-RouteWeaver-Enrollment`.

- `GET /api/agent/instances/{instanceId}/desired?after={generation}`: raw `Desired` JSON, or HTTP 204 when unchanged.
- `POST /api/agent/instances/{instanceId}/observations`: raw redacted `State`; HTTP 200/204 receipt. Reporting does not manufacture application success.
- `POST /api/agent/instances/{instanceId}/meter-batches`: raw `MeterBatch`; exact `MeterReceipt {streamEpoch,sequence,digest}` after durable acceptance.
- POST `Idempotency-Key` is SHA256 of the exact immutable request bytes. The server must bind/deduplicate that key and authenticate the scope independently of these headers.

Runtime `State.reportSequence` is an optional decimal string for compatibility.
The production driver now obtains durable, enrollment-scoped snapshots through
`Reconciler.ObservationReport`. The server rejects older or conflicting sequences,
ACKs exact retries without refreshing receipt time, and rejects unsequenced
reports once an enrollment has adopted ordered reporting. Upgrade the control
plane before agents; keep the agent journal across restart. Legacy-only agents
retain their ordering limitation until upgraded. See
`docs/verification/RUNTIME-REPORT-ORDERING-2026-11-10.md` for rollout/recovery limits.

No user-session credential is implicitly reused as an agent token. Tokens are neither created nor persisted by this package. Actual enrollment, external credentials and deployment remain separately authorized operational work.

## Verification evidence (2026-10-19)

Run local seams, CLI and race tests:

```sh
scripts/go.sh test -race ./internal/agent ./cmd/node-agent
scripts/go.sh vet ./internal/agent ./cmd/node-agent
```

Pinned native checks and selected real runtime fixtures:

```sh
ROUTEWEAVER_CORE_BIN_DIR=/workspace/shared/routeweaver-tools/cores \
ROUTEWEAVER_NATIVE_PROCESS_TESTS=xray \
scripts/go.sh test -race -v ./internal/agent
```

Executed successfully in this workspace:

- Xray and sing-box native parse checks with exact binaries.
- Fixture executable exact-argv/version-mismatch/timeout/output-limit/error-redaction tests.
- Fencing, same-generation conflict, serialized late activation, restart/lost-ACK recovery, known-not-applied pointer restoration, fresh-generation rollback, scope/path/digest/drift checks, clock rollback, denial/expiry restriction (including unobserved first activation), private summaries and exclusive-writer tests.
- Durable meter sequence/receipt/restart tests; outbound TLS/auth/scope/retry/redirect/strict-JSON tests; full synthetic TLS desired → reconciliation → observed report → meter ACK driver test; slow-control-plane lease-expiry test.
- **Real Xray** process start, observe, restart/recover, generation replacement and verified cleanup.
- **Real Xray two-hop loopback SOCKS**: fixture-authenticated client → owned core A → owned core B → local TCP echo. Stopping B makes a fresh flow fail rather than silently bypassing it. These smoke configurations are handwritten runtime fixtures, not evidence about the server renderer or complete product deployment path.
- **Separately joined managed CP/native path**: `TestNativePublishedManagedPrincipalEndToEnd` provisions principals through the real local API, applies immutable rendered artifacts through the agent, and measures actual native payload and exact quota settlement, including packaged TLS and group/stream limits. The integrated managed gate also covers selective principal paths and broker-EOF shutdown/final journal. This is still not real-VPS acceptance.

**Blocked, not passed:** sing-box actual `run` in this workspace fails before listeners with `initialize network: create netlink socket: operation not permitted`. Native `check` does pass. No privilege/network-setting bypass was attempted. Select sing-box runtime tests only in a permitted environment using `ROUTEWEAVER_NATIVE_PROCESS_TESTS=xray,sing-box`.

**Unrun:** real VPS installation, public network paths, production enrollment/credential issuance, external control-plane/node connectivity, sustained-load capacity and broad OS/host failure injection. Real local CP/native enforcement and bounded store performance characterizations have run; neither is a production deployment, a fleet SLA or a formal proof.

## Release gates and explicit limitations

1. Authenticate and scope production enrollment, token/certificate lifecycle and operator-supplied endpoint identity; exercise the production CP/agent wire lifecycle under security review. The tested real local CP/agent lifecycle uses synthetic credentials and does not establish production enrollment.
2. Measure supported native configuration, reload/restart downtime, process startup readiness and end-to-end route probes. A process alive for a startup grace period may still fail later. The driver observes/restricts locally; it does not assert arbitrary services are healthy.
3. Isolated sing-box runtime evidence is blocked here. Verify it in a permitted environment before enabling that target for production.
4. Durable launch intent is recorded before spawning. A crash between spawn and completed PID journal leaves an explicit unknown/pending record, not permission to spawn another core. Parent-death signaling limits direct-child survival but is not a proof covering all OS crashes or descendants. Resolve the birth window and descendant model before production supervision.
5. Private local POSIX storage, working fsync/atomic rename/locking, Linux `/proc`/pidfd availability and a trusted binary/root are assumptions. Network filesystems, administrator out-of-band edits, disk corruption, process-ID identity guarantees across hostile OS behavior and unbounded artifact retention are not solved.
6. Only the managed adapters (`routeweaver/managed-xray` and `routeweaver/managed-sing-box`) are supported for server instances; both embed per-account admission, revocation, local expiry, rate buckets, and byte budgets within their declared envelopes. Their at-most-30-second leases are distinct from the configured instance `PolicyLease`. Production enforcement latency, reboot/clock behavior and the wider OS/crash envelope still require acceptance; no unlimited offline authorization or instant fleet-wide effect is claimed.
7. The managed adapters have attributed native counter/journal paths and authoritative CP account-global IP/stream admission. Admitted payload, canonical quota settlement and provider IN+OUT remain distinct. Counter resets/gaps and crash uncertainty retain conservative holds; no per-byte WAL, remote-receipt meter, automatic uncertain-byte refund or arbitrary multi-control-plane availability is claimed.
8. Unknown or unsupported runtime behavior blocks; no alternate exit, silently dropped policy, optimistic green state or automatic replay is substituted.

## Immutable local adapter lifecycle

The opt-in managed adapters (`routeweaver/managed-xray@26.10.31-rw1` and `routeweaver/managed-sing-box@1.14.4-rw1`) are launched from explicitly verified local operator paths (`--managed-xray-binary`, `--managed-sing-box-binary`); official client compatibility cores (Xray 26.3.27/26.10.31, sing-box 1.14.3/1.14.4, Mihomo 1.19.32) are used only for subscription export/client testing, not server instances. Unsupported adapter, version, or runtime formats fail with actionable errors.


## Production lifecycle remediation (2026-10-31)

R01–R03 add explicit continuous foreground operation without weakening bounded
local test sessions, fresh observations of owned-process loss, and conservative
startup descendant handling. See the [operator lifecycle/runbook](../../cmd/node-agent/README.md#continuous-service-operation-and-recovery).
Clean restart preserves generation fences: a stopped runtime needs a newer
control-plane Desired generation, not automatic replay. Manual deployments require
reviewed operator action; explicit Fleet continuous-service intents permit bounded,
revalidated CP recovery and identity-bound lease refresh. `--service` alone does
not grant ongoing authority. See the paired [CP acceptance](../../docs/verification/CONTINUOUS-SERVICE-CP-2026-10-31.md). Early launch identity
failure retains pending ownership and requires investigation. Local signal and
benign-process tests are not production deployment or sustained-soak evidence.
