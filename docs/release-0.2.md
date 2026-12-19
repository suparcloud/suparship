# Suparship 0.2 candidate

This inventory describes the proposed release. A passing check covers only the
scenario it exercised. See the [release plan](release-plan-1.0.md) for exit criteria.

| Capability | Target maturity | Operator guidance |
| --- | --- | --- |
| Verified promotion, pinned staging and rollback | Stable pending upgrade rehearsal | [Upgrade Kargo permissions and review history compatibility](verified-release-upgrade.md) |
| Persistent validation | Stable pending rehearsal | [Check the validation target before enabling](release-validation.md) |
| Managed and ephemeral validation | Beta | Confirm cleanup and storage policy before enabling disposable workloads |
| Projected reads and live refresh | Beta | [Check freshness and observation limits](read-model.md) |
| Private registries and deployment notifications | Stable pending integration checks | Test credentials and notification routing on a non-production app |
| Change reviews and Argo CD diff | Beta | [Configure optional reviews](change-reviews.md) and test approval enforcement |
| Contextual assistant | Beta | Configure an approved provider and credential reference before use |

Existing release controllers retain their recovery responsibilities. No general
task database is required for this release. The shared queue and Git workspace
changes move to the 0.3 foundation milestone.
