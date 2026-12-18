# Bounded Formal Verification Evidence

Generated directly by running `./tools/cloudproto/formal/check --write-evidence`.

## Environment & Tooling

- **Generated (UTC):** `2026-12-18 14:16:07Z`
- **Model checker:** `TLC2 Version 2.19 of 08 August 2024 (rev: 5a47802) (tla2tools.jar 1.7.4)`
- **Jar SHA-256:** `936a262061c914694dfd669a543be24573c45d5aa0ff20a8b96b23d01e050e88`
- **Java runtime:** `openjdk version "19" 2022-09-20`
- **Host platform:** `Darwin arm64`
- **Total runs:** `100` (all matched expected outcome in `53.8s`)

## Summary by Specification

| Spec | Baseline distinct states | States generated | Graph depth | Safety invariants | Baseline cover runs | Other runs |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| `KeyIsolation.tla` | 232,660 | 1,571,421 | 28 | 6 | 3 | 21 |
| `RevocationAndDelivery.tla` | 208,482 | 1,058,016 | 13 | 5 | 4 | 9 |
| `SingleWriterRollback.tla` | 8,208 | 22,441 | 18 | 9 | 3 | 14 |
| `ApiBrokerBudget.tla` | 345,320, 298,964, 345,320, 378,760 | 1,515,221, 1,304,939, 1,462,981, 1,366,081 | 22, 20, 22, 22 | 10 | 7 | 16 |
| `DeploymentAccess.tla` | 119,705 | 756,629 | 17 | 8 | 4 | 11 |

## Detailed Run Table

Every `hold` run exhaustively explored its bounded state graph with zero invariant violations.
Each expected violation ran single-worker BFS (`-workers 1`) to find a shortest counterexample trace.

| Spec | Check | Kind | Target rule(s) | Expect | Got | Distinct states | States generated | Depth / trace | Time |
| --- | --- | --- | --- | --- | --- | ---: | ---: | ---: | ---: |
| `KeyIsolation` | `ki-baseline` | baseline | `NoCrossAppKeyLeak, OnlyMeasuredCleanVMHoldsBKey, NoReleaseToUnauthorizedRecipient, AtMostOneRecipientForB, NoStaleRelease, CompromisedACannotForgePCR16` | hold | **hold** | 232,660 | 1,571,421 | depth 28 | 2.91s |
| `KeyIsolation` | `ki-baseline` | baseline | `CoverLegitBCompletes` | break | **break** | 24,381 | 118,294 | trace 11 states | 1.68s |
| `KeyIsolation` | `ki-baseline` | baseline | `CoverHostileAttacksExercised` | break | **break** | 4,404 | 16,255 | trace 8 states | 1.09s |
| `KeyIsolation` | `ki-baseline` | baseline | `CoverLinearizedPendingKmsAfterRetire` | break | **break** | 2,118 | 6,936 | trace 7 states | 1.01s |
| `KeyIsolation` | `ki-defense-kms-pcr0` | defense | `NoCrossAppKeyLeak, OnlyMeasuredCleanVMHoldsBKey, NoReleaseToUnauthorizedRecipient, AtMostOneRecipientForB, NoStaleRelease, CompromisedACannotForgePCR16` | hold | **hold** | 268,372 | 1,808,733 | depth 28 | 2.70s |
| `KeyIsolation` | `ki-defense-kms-pcr0` | defense | `CoverKmsOnlyRejectedPCR0` | break | **break** | 927 | 2,589 | trace 6 states | 1.00s |
| `KeyIsolation` | `ki-defense-kms-pcr16` | defense | `NoCrossAppKeyLeak, OnlyMeasuredCleanVMHoldsBKey, AtMostOneRecipientForB, NoStaleRelease, CompromisedACannotForgePCR16` | hold | **hold** | 459,668 | 3,117,517 | depth 28 | 3.38s |
| `KeyIsolation` | `ki-defense-kms-pcr16` | defense | `CoverKmsOnlyRejectedPCR16` | break | **break** | 812 | 2,094 | trace 6 states | 0.98s |
| `KeyIsolation` | `ki-defense-issuer-pcr16` | defense | `NoCrossAppKeyLeak, OnlyMeasuredCleanVMHoldsBKey, AtMostOneRecipientForB, NoStaleRelease, CompromisedACannotForgePCR16` | hold | **hold** | 439,988 | 2,995,701 | depth 28 | 3.75s |
| `KeyIsolation` | `ki-neg-no-key-pin` | negative | `NoReleaseToUnauthorizedRecipient` | break | **break** | 909 | 2,491 | trace 6 states | 0.98s |
| `KeyIsolation` | `ki-neg-reissue-after-spend` | negative | `NoStaleRelease` | break | **break** | 8,740 | 36,308 | trace 9 states | 1.25s |
| `KeyIsolation` | `ki-neg-reissue-two-recipients` | negative | `AtMostOneRecipientForB` | break | **break** | 34,379 | 157,501 | trace 11 states | 1.77s |
| `KeyIsolation` | `ki-neg-no-pcr0-both` | negative | `NoCrossAppKeyLeak` | break | **break** | 2,222 | 7,348 | trace 7 states | 0.94s |
| `KeyIsolation` | `ki-neg-no-pcr0-both` | negative | `OnlyMeasuredCleanVMHoldsBKey` | break | **break** | 2,222 | 7,348 | trace 7 states | 0.90s |
| `KeyIsolation` | `ki-neg-no-pcr16-both` | negative | `NoCrossAppKeyLeak` | break | **break** | 4,674 | 16,638 | trace 8 states | 1.04s |
| `KeyIsolation` | `ki-neg-no-pcr16-both` | negative | `OnlyMeasuredCleanVMHoldsBKey` | break | **break** | 2,057 | 6,386 | trace 7 states | 0.99s |
| `KeyIsolation` | `ki-neg-no-assignment-gate` | negative | `NoStaleRelease` | break | **break** | 2,118 | 6,891 | trace 7 states | 0.98s |
| `KeyIsolation` | `ki-neg-no-challenge-fresh` | negative | `NoStaleRelease` | break | **break** | 1,726 | 5,236 | trace 7 states | 0.79s |
| `KeyIsolation` | `ki-neg-no-recipient-wrap` | negative | `NoCrossAppKeyLeak` | break | **break** | 879 | 2,376 | trace 6 states | 0.78s |
| `KeyIsolation` | `ki-assump-host-kms-role` | assumption | `NoCrossAppKeyLeak` | break | **break** | 8 | 8 | trace 2 states | 0.71s |
| `KeyIsolation` | `ki-neg-shared-kms-key` | negative | `NoCrossAppKeyLeak` | break | **break** | 6,575 | 25,571 | trace 9 states | 1.07s |
| `KeyIsolation` | `ki-neg-unlocked-pcr16` | negative | `CompromisedACannotForgePCR16` | break | **break** | 605 | 1,487 | trace 6 states | 0.82s |
| `KeyIsolation` | `ki-neg-unlocked-pcr16-leak` | negative | `NoCrossAppKeyLeak` | break | **break** | 10,736 | 42,580 | trace 9 states | 1.18s |
| `KeyIsolation` | `ki-neg-no-bundle-verify` | negative | `NoCrossAppKeyLeak` | break | **break** | 5,110 | 18,126 | trace 8 states | 1.15s |
| `KeyIsolation` | `ki-assump-no-nitro-mem` | assumption | `NoCrossAppKeyLeak` | break | **break** | 4,508 | 16,926 | trace 8 states | 1.19s |
| `RevocationAndDelivery` | `rev-baseline` | baseline | `NoDeliveryToRevokedViewer, ForgedLambdaCannotAuthorize, NoDeliveryFromStaleAssignment, NoMismatchedOrForgedReply, NoExpiredDelivery` | hold | **hold** | 208,482 | 1,058,016 | depth 13 | 1.57s |
| `RevocationAndDelivery` | `rev-baseline` | baseline | `CoverRevocationAndPeerSurvival` | break | **break** | 26,595 | 82,793 | trace 8 states | 1.42s |
| `RevocationAndDelivery` | `rev-baseline` | baseline | `CoverMoveBlocksOldServesNew` | break | **break** | 26,991 | 84,736 | trace 8 states | 1.41s |
| `RevocationAndDelivery` | `rev-baseline` | baseline | `CoverSpliceAndForgeryBlocked` | break | **break** | 10,191 | 26,945 | trace 7 states | 1.09s |
| `RevocationAndDelivery` | `rev-baseline` | baseline | `CoverCrossParticleSpliceAndExpiry` | break | **break** | 27,302 | 86,349 | trace 8 states | 1.32s |
| `RevocationAndDelivery` | `rev-neg-split-send` | negative | `NoDeliveryToRevokedViewer` | break | **break** | 3,241 | 7,094 | trace 6 states | 0.89s |
| `RevocationAndDelivery` | `rev-neg-split-send` | negative | `NoDeliveryFromStaleAssignment` | break | **break** | 3,244 | 7,101 | trace 6 states | 0.84s |
| `RevocationAndDelivery` | `rev-neg-split-send` | negative | `NoExpiredDelivery` | break | **break** | 9,903 | 26,385 | trace 7 states | 0.88s |
| `RevocationAndDelivery` | `rev-neg-no-delivery-recheck` | negative | `NoDeliveryToRevokedViewer` | break | **break** | 714 | 1,187 | trace 5 states | 0.73s |
| `RevocationAndDelivery` | `rev-neg-lambda-only` | negative | `ForgedLambdaCannotAuthorize` | break | **break** | 14 | 16 | trace 3 states | 0.67s |
| `RevocationAndDelivery` | `rev-neg-no-assign-check` | negative | `NoDeliveryFromStaleAssignment` | break | **break** | 739 | 1,232 | trace 5 states | 0.74s |
| `RevocationAndDelivery` | `rev-neg-no-reply-binding` | negative | `NoMismatchedOrForgedReply` | break | **break** | 787 | 1,324 | trace 5 states | 0.71s |
| `RevocationAndDelivery` | `rev-neg-no-reply-auth` | negative | `NoMismatchedOrForgedReply` | break | **break** | 183 | 270 | trace 4 states | 0.71s |
| `RevocationAndDelivery` | `rev-neg-no-expiry-check` | negative | `NoExpiredDelivery` | break | **break** | 2,944 | 6,166 | trace 6 states | 0.75s |
| `SingleWriterRollback` | `sw-baseline` | baseline | `SingleActiveOwnerEpoch, NoFencedZombieCommit, NoForkOrSplitBrain, AckedWritesDurable, NoAckedWriteLostOnCrash, NoRollbackManifest, NoRollbackOnActivation, NoStaleSnapshotLoaded, ManifestPointsToDurableBlob` | hold | **hold** | 8,208 | 22,441 | depth 18 | 1.64s |
| `SingleWriterRollback` | `sw-baseline` | baseline | `CoverHandoffAndZombieFenced` | break | **break** | 399 | 763 | trace 8 states | 0.74s |
| `SingleWriterRollback` | `sw-baseline` | baseline | `CoverCrashRestoreAndRollbackBlocked` | break | **break** | 2,759 | 6,651 | trace 12 states | 0.78s |
| `SingleWriterRollback` | `sw-baseline` | baseline | `CoverFailedHandoffKeepsOriginal` | break | **break** | 81 | 124 | trace 6 states | 0.73s |
| `SingleWriterRollback` | `sw-defense-no-parent` | defense | `SingleActiveOwnerEpoch, NoFencedZombieCommit, NoForkOrSplitBrain, AckedWritesDurable, NoAckedWriteLostOnCrash, NoRollbackManifest, NoRollbackOnActivation, NoStaleSnapshotLoaded, ManifestPointsToDurableBlob` | hold | **hold** | 8,208 | 22,441 | depth 18 | 0.86s |
| `SingleWriterRollback` | `sw-defense-no-load` | defense | `SingleActiveOwnerEpoch, NoFencedZombieCommit, NoForkOrSplitBrain, AckedWritesDurable, NoAckedWriteLostOnCrash, NoRollbackManifest, NoRollbackOnActivation, ManifestPointsToDurableBlob` | hold | **hold** | 16,616 | 56,688 | depth 18 | 0.83s |
| `SingleWriterRollback` | `sw-neg-no-fence-commit` | negative | `NoFencedZombieCommit` | break | **break** | 40 | 52 | trace 5 states | 0.70s |
| `SingleWriterRollback` | `sw-neg-no-fence-commit` | negative | `NoRollbackOnActivation` | break | **break** | 83 | 120 | trace 6 states | 0.71s |
| `SingleWriterRollback` | `sw-neg-ack-before-commit` | negative | `AckedWritesDurable` | break | **break** | 2 | 2 | trace 2 states | 0.67s |
| `SingleWriterRollback` | `sw-neg-ack-before-commit` | negative | `NoAckedWriteLostOnCrash` | break | **break** | 8 | 8 | trace 3 states | 0.65s |
| `SingleWriterRollback` | `sw-neg-no-load-pin` | negative | `NoStaleSnapshotLoaded` | break | **break** | 16 | 20 | trace 4 states | 0.66s |
| `SingleWriterRollback` | `sw-neg-no-cutover-head` | negative | `NoRollbackOnActivation` | break | **break** | 79 | 122 | trace 6 states | 0.70s |
| `SingleWriterRollback` | `sw-neg-no-rollback-checks` | negative | `NoRollbackOnActivation` | break | **break** | 44 | 59 | trace 5 states | 0.69s |
| `SingleWriterRollback` | `sw-neg-no-rollback-checks` | negative | `NoStaleSnapshotLoaded` | break | **break** | 16 | 20 | trace 4 states | 0.67s |
| `SingleWriterRollback` | `sw-neg-no-parent-seq` | negative | `NoForkOrSplitBrain` | break | **break** | 692 | 1,372 | trace 9 states | 0.74s |
| `SingleWriterRollback` | `sw-neg-no-parent-seq` | negative | `AckedWritesDurable` | break | **break** | 692 | 1,372 | trace 9 states | 0.73s |
| `SingleWriterRollback` | `sw-neg-manifest-rollback` | negative | `NoRollbackManifest` | break | **break** | 7,361 | 18,242 | trace 12 states | 0.83s |
| `SingleWriterRollback` | `sw-neg-no-blob-durable` | negative | `ManifestPointsToDurableBlob` | break | **break** | 7 | 7 | trace 3 states | 0.68s |
| `ApiBrokerBudget` | `api-baseline` | baseline | `OneUsePerRequest, ParticleBudgetBound, GlobalBudgetBound, RateLimitBound, NoCrossParticleBilling, NoTamperedProviderCall, NoCallWithoutFreshAuthApproval, NoCallOnExpiredApproval, NoCallOnExpiredGrant, NoAnswerDeliveredToRevokedViewer` | hold | **hold** | 345,320 | 1,515,221 | depth 22 | 2.71s |
| `ApiBrokerBudget` | `api-baseline` | baseline | `CoverParticleBudgetRaceAndDelivery` | break | **break** | 16,599 | 38,687 | trace 11 states | 1.17s |
| `ApiBrokerBudget` | `api-baseline` | baseline | `CoverRevocationPathsBlocked` | break | **break** | 16,468 | 38,396 | trace 11 states | 1.23s |
| `ApiBrokerBudget` | `api-baseline` | baseline | `CoverTamperAndCrossParticleBlocked` | break | **break** | 47 | 69 | trace 4 states | 0.74s |
| `ApiBrokerBudget` | `api-baseline` | baseline | `CoverApprovalAndGrantExpiryBlocked` | break | **break** | 22,528 | 54,487 | trace 11 states | 1.41s |
| `ApiBrokerBudget` | `api-global-budget-baseline` | baseline | `OneUsePerRequest, ParticleBudgetBound, GlobalBudgetBound, RateLimitBound, NoCrossParticleBilling, NoTamperedProviderCall, NoCallWithoutFreshAuthApproval, NoCallOnExpiredApproval, NoCallOnExpiredGrant, NoAnswerDeliveredToRevokedViewer` | hold | **hold** | 298,964 | 1,304,939 | depth 20 | 2.25s |
| `ApiBrokerBudget` | `api-global-budget-baseline` | baseline | `CoverGlobalBudgetRaceAndDelivery` | break | **break** | 19,405 | 46,259 | trace 11 states | 1.36s |
| `ApiBrokerBudget` | `api-ratelimit-baseline` | baseline | `OneUsePerRequest, ParticleBudgetBound, GlobalBudgetBound, RateLimitBound, NoCrossParticleBilling, NoTamperedProviderCall, NoCallWithoutFreshAuthApproval, NoCallOnExpiredApproval, NoCallOnExpiredGrant, NoAnswerDeliveredToRevokedViewer` | hold | **hold** | 345,320 | 1,462,981 | depth 22 | 2.53s |
| `ApiBrokerBudget` | `api-ratelimit-baseline` | baseline | `CoverRateLimitEnforced` | break | **break** | 16,599 | 38,687 | trace 11 states | 1.34s |
| `ApiBrokerBudget` | `api-retry-baseline` | baseline | `OneUsePerRequest, ParticleBudgetBound, GlobalBudgetBound, RateLimitBound, NoCrossParticleBilling, NoTamperedProviderCall, NoCallWithoutFreshAuthApproval, NoCallOnExpiredApproval, NoCallOnExpiredGrant, NoAnswerDeliveredToRevokedViewer` | hold | **hold** | 378,760 | 1,366,081 | depth 22 | 2.55s |
| `ApiBrokerBudget` | `api-retry-baseline` | baseline | `CoverTimeoutRetryBlocked` | break | **break** | 5,146 | 11,619 | trace 9 states | 1.07s |
| `ApiBrokerBudget` | `api-neg-nonatomic-particle-budget` | negative | `GlobalBudgetBound, RateLimitBound` | hold | **hold** | 406,722 | 1,783,016 | depth 24 | 2.81s |
| `ApiBrokerBudget` | `api-neg-nonatomic-particle-budget` | negative | `ParticleBudgetBound` | break | **break** | 13,887 | 31,644 | trace 11 states | 1.33s |
| `ApiBrokerBudget` | `api-neg-nonatomic-global-budget` | negative | `ParticleBudgetBound, RateLimitBound` | hold | **hold** | 373,930 | 1,631,976 | depth 24 | 2.92s |
| `ApiBrokerBudget` | `api-neg-nonatomic-global-budget` | negative | `GlobalBudgetBound` | break | **break** | 13,927 | 31,752 | trace 11 states | 1.39s |
| `ApiBrokerBudget` | `api-neg-nonatomic-ratelimit` | negative | `ParticleBudgetBound, GlobalBudgetBound` | hold | **hold** | 406,722 | 1,689,512 | depth 24 | 2.59s |
| `ApiBrokerBudget` | `api-neg-nonatomic-ratelimit` | negative | `RateLimitBound` | break | **break** | 13,887 | 31,644 | trace 11 states | 1.37s |
| `ApiBrokerBudget` | `api-neg-no-one-use-nonce` | negative | `OneUsePerRequest` | break | **break** | 10,620 | 23,882 | trace 10 states | 1.37s |
| `ApiBrokerBudget` | `api-neg-no-live-challenge` | negative | `NoCallWithoutFreshAuthApproval` | break | **break** | 163 | 301 | trace 5 states | 1.02s |
| `ApiBrokerBudget` | `api-neg-no-approval-expiry` | negative | `NoCallOnExpiredApproval` | break | **break** | 2,330 | 5,238 | trace 8 states | 1.14s |
| `ApiBrokerBudget` | `api-neg-no-grant-expiry` | negative | `NoCallOnExpiredGrant` | break | **break** | 4,942 | 10,989 | trace 9 states | 1.12s |
| `ApiBrokerBudget` | `api-neg-no-iam-separation` | negative | `NoCallWithoutFreshAuthApproval` | break | **break** | 498 | 1,017 | trace 6 states | 0.89s |
| `ApiBrokerBudget` | `api-neg-no-digest-verify` | negative | `NoTamperedProviderCall` | break | **break** | 719 | 1,184 | trace 6 states | 0.84s |
| `ApiBrokerBudget` | `api-neg-no-digest-verify` | negative | `NoCrossParticleBilling` | break | **break** | 708 | 1,164 | trace 6 states | 0.85s |
| `ApiBrokerBudget` | `api-neg-trust-vm-particle` | negative | `NoCrossParticleBilling` | break | **break** | 967 | 2,113 | trace 6 states | 0.85s |
| `ApiBrokerBudget` | `api-neg-split-send` | negative | `NoAnswerDeliveredToRevokedViewer` | break | **break** | 5,161 | 11,760 | trace 9 states | 1.01s |
| `ApiBrokerBudget` | `api-neg-no-answer-recheck` | negative | `NoAnswerDeliveredToRevokedViewer` | break | **break** | 2,314 | 5,191 | trace 8 states | 0.96s |
| `DeploymentAccess` | `dep-baseline` | baseline | `NoSilentViewerExpansion, EffectiveViewersMatchPolicy, ExactReleaseApprovalRequired, NoSilentCapabilityExpansion, CapabilityUseRequiresLiveApproval, ImmutableParticleBindings, DistinctOriginsAcrossParticles, RunningBundleMatchesActiveDeploy` | hold | **hold** | 119,705 | 756,629 | depth 17 | 1.59s |
| `DeploymentAccess` | `dep-baseline` | baseline | `CoverCleanDeployAndViewerSurvival` | break | **break** | 5,964 | 16,943 | trace 6 states | 1.01s |
| `DeploymentAccess` | `dep-baseline` | baseline | `CoverSilentExpansionsBlocked` | break | **break** | 23,042 | 78,028 | trace 7 states | 1.44s |
| `DeploymentAccess` | `dep-baseline` | baseline | `CoverHostileBundlesBlocked` | break | **break** | 18,387 | 58,228 | trace 7 states | 1.34s |
| `DeploymentAccess` | `dep-baseline` | baseline | `CoverOwnerRevokeBlocksUseAndRedeploy` | break | **break** | 98,991 | 577,798 | trace 11 states | 4.83s |
| `DeploymentAccess` | `dep-defense-release-pins-binding` | defense | `NoSilentViewerExpansion, EffectiveViewersMatchPolicy, ExactReleaseApprovalRequired, NoSilentCapabilityExpansion, CapabilityUseRequiresLiveApproval, ImmutableParticleBindings, DistinctOriginsAcrossParticles, RunningBundleMatchesActiveDeploy` | hold | **hold** | 94,577 | 493,465 | depth 17 | 1.68s |
| `DeploymentAccess` | `dep-neg-no-release-approval` | negative | `ExactReleaseApprovalRequired` | break | **break** | 116 | 123 | trace 3 states | 0.81s |
| `DeploymentAccess` | `dep-neg-no-cap-approval` | negative | `NoSilentCapabilityExpansion` | break | **break** | 3,355 | 9,322 | trace 6 states | 1.01s |
| `DeploymentAccess` | `dep-neg-no-live-cap-use` | negative | `CapabilityUseRequiresLiveApproval` | break | **break** | 30,733 | 115,618 | trace 8 states | 1.69s |
| `DeploymentAccess` | `dep-neg-deploy-mutates-sharing` | negative | `NoSilentViewerExpansion` | break | **break** | 132 | 162 | trace 3 states | 0.83s |
| `DeploymentAccess` | `dep-neg-deploy-mutates-sharing` | negative | `EffectiveViewersMatchPolicy` | break | **break** | 132 | 162 | trace 3 states | 0.79s |
| `DeploymentAccess` | `dep-neg-mutable-bindings` | negative | `ImmutableParticleBindings` | break | **break** | 143 | 182 | trace 3 states | 0.78s |
| `DeploymentAccess` | `dep-neg-mutable-bindings` | negative | `DistinctOriginsAcrossParticles` | break | **break** | 143 | 182 | trace 3 states | 0.77s |
| `DeploymentAccess` | `dep-neg-no-bundle-verify` | negative | `RunningBundleMatchesActiveDeploy` | break | **break** | 30 | 30 | trace 2 states | 0.74s |
| `DeploymentAccess` | `dep-neg-app-mutates-auth` | negative | `NoSilentViewerExpansion` | break | **break** | 171 | 326 | trace 3 states | 0.77s |
| `DeploymentAccess` | `dep-neg-app-mutates-auth` | negative | `EffectiveViewersMatchPolicy` | break | **break** | 171 | 326 | trace 3 states | 0.71s |

## Reproducing This Report

```sh
tools/cloudproto/formal/check
# Keep raw TLC output and shortest counterexample traces:
tools/cloudproto/formal/check --out /tmp/cloudproto-formal-traces
```
