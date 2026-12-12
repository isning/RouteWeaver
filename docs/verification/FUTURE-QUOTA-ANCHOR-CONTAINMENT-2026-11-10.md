# Future quota-anchor containment, 2026-11-10

## Reproduction and scope

On baseline `aa8c7efd2bf3416d2c87c1d3336b22df461a92f3`, a synthetic
finite-quota entitlement with an already-passed service start and a future cycle
anchor could admit 100 bytes, settle all 100 bytes, then admit another ceiling
before the anchor. The current usage window began in the future, excluding the
settlement; the closed reservation no longer consumed the available budget.
The same condition exists for `none` when its explicit anchor is in the future.
This was reproduced in local storage/admission tests, not observed in production.

## Conservative safeguard

Finite quota issuance now returns the existing `accounting-pending` reason while
the computed cycle start is later than evaluation time. The shared usage
eligibility check also prevents service-policy-fenced writes from granting access
on that empty future window. Byte issuance has a second defensive check.

This is a reversible fail-closed safety hold, not a new definition of quota
periods. It has an availability consequence: an otherwise active finite-quota
entitlement cannot receive a new or increased byte budget until its calendar is
usable. It does not rewrite `StartsAt`, the anchor, service validity or UI quota
history, and does not claim that the quota is exhausted. No unrelated policy,
public endpoint or status vocabulary was added.

Settlement remains before eligibility. Already-issued budgets can report partial
or final usage, including exact retries; a denied renewal commits that settlement
without increasing the ceiling or extending its lease. The canonical ledger is
preserved. At the anchor, this guard releases and existing calendar rules apply.
Unlimited quota and legacy zero-anchor no-reset behavior are unchanged.

## Accounting decisions clarified on 2026-11-22

The product rule is now explicit: when an entitlement's `StartsAt` is earlier
than its cycle anchor, the user receives no service before the anchor and no
quota is consumed in that interval. Service and the new cycle quota begin at the
anchor. There is no introductory consumption to reset or carry forward. The
cycle anchor remains the accounting-window boundary; earlier historical ledger
records are not rewritten, refunded, or moved. Any settlement from a budget
issued by an older implementation remains auditable historical usage rather
than a new pre-anchor grant.

One separate policy-edit question remains open: whether changing an established
anchor may exclude already-settled usage, or must use a separately reviewed,
auditable reset operation. No calendar/ledger migration or retroactive debit or
refund was performed. Original measurements remain unchanged.

No live accounts, nodes, enrollment or production data were inspected or
modified for this decision.

## Verification

Public storage/admission seams in `admission_future_anchor_test.go` cover:

- future finite anchors for monthly, anniversary, fixed-days and none;
- exact anchor equality, unlimited quotas and legacy zero anchors;
- existing pre-fix budgets, partial/final settlement and idempotent replay;
- no increased ceiling/lease extension, unchanged ledger on admission denial and
  preserved historical pre-anchor usage;
- shared service-policy-fence rejection without partial writes;
- hold-to-anchor resumption without changing the saved policy or inventing usage.

The clarified policy is covered at the public service, admission, policy-fence
and publication boundaries: before the anchor service access is denied and no
new byte budget is issued; at the anchor service becomes active and the cycle
quota is available. Existing settled history remains intact.

The initial future-anchor admission and service-fence tests failed before the
safeguard and passed afterward. Focused quota/admission/fence regressions and the
new suite with `-race -p=1` passed locally. Independent source review found no
blocking issue. Focused checks do not substitute for the exact-commit aggregate
CI, native runtime or deployed acceptance.
