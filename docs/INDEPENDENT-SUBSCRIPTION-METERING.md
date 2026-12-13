# Unified per-subscription metering

Every standard subscription (`Output`) created or published via `POST /api/me/outputs` and `POST /api/me/outputs/{id}/publish` natively allocates and binds dedicated per-subscription credentials on managed multi-principal `ForwardingPath` routes. There is no separate `/api/me/outputs/independent` endpoint, reservation queue, or `PrincipalDelegation` opt-in workflow.

## Provisioning and lifecycle

1. **Creation and publication (`POST /api/me/outputs`, `POST /api/me/outputs/{id}/publish`)**:
   - For every entitled `ForwardingPath` entry referenced in `Profile.PlatformEntryIDs` whose entry listener uses `principals` authentication on a managed runtime, the control plane allocates a dedicated per-output principal (`SubjectID`, `CredentialVersion: "out_..."`, multi-hop transit principals where applicable), an isolated `PublicEntryGrant` (`og_*` with `OutputID` and `OutputRevision`), an `EntryAdmissionBinding`, an immutable `OutputAttributionClaim`, and a `MeterBinding` in one atomic SQLite transaction together with the published `Output` and feed token.
   - Profiles mixing managed `ForwardingPath` entries with imported external sources or static entries are natively supported: managed `ForwardingPath` routes receive isolated per-output metering (`trafficAttribution: "independent-managed"`), while external third-party nodes pass through unchanged.
   - Rule, policy-group, template, or client-option updates republished via `POST /api/me/outputs/{id}/publish` reuse existing active per-output grants without rotating node credentials or reloading cores unless routes were added/removed or the user's base route grant was rotated.
   - Enrolled active `CoreInstance`s serving affected `ForwardingPath`s automatically compile and roll out the updated principal set via long-poll wakeup while preserving the instance's standing service authority.

2. **Revocation and deletion (`POST /api/me/outputs/{id}/revoke`, `DELETE /api/me/outputs/{id}`)**:
   - Revoking or deleting a subscription atomically invalidates its bearer feed token, marks all owned `og_*` grants `Revoked: true` (immediately denying admission), removes their principals and per-user transit connectors from `ForwardingPath`s, and triggers automatic `InstanceDeployment` rollout on affected running instances.
   - Admin revocation or credential rotation of a user's base route grant cascades revocation to all per-output grants derived from that route and flags affected subscriptions with `OUTPUT_REPUBLISH_REQUIRED`.

## Ledger and usage reporting

- Admission leases snapshot `OutputID` and `OutputRevision` from the verified `EntryAdmissionBinding` and `OutputAttributionClaim`; settled bytes post immutable `MeterRecord` entries carrying `OutputID`.
- `GET /api/me/output-usage` aggregates current-cycle `rawBytes` and `weightedBytes` per `OutputID` alongside any `unattributedRawBytes` from unmanaged/shared legacy counters. Historical cycle traffic from revoked or deleted subscriptions remains preserved in the ledger until cycle reset.
