# Confidential vault reader experiment

For the separate [AO hosted reader and opt-in chat](cloudserver/README.md), use its own build and security guide.

[The feasibility plan](../../../docs/efforts/2026-12-16-16-26-rhizome-cloud-aws-feasibility.md) compares ECS confidential tasks and self-managed Firecracker confidential sandboxes. This is a synthetic, read-only experiment. Keep customer data and production credentials out of it.

## Local hosted reader

The [local-only GitHub and warm reader trial](LOCAL.md) exercises signed push handling, watched projections, authorized browser updates and the pooled reader. It uses synthetic inputs without provisioning. The instructions below describe the earlier feasibility harness.

## Build and test without an AWS session

Run these commands from the repository root with Go, Docker with Linux ARM64 support, OpenSSL, Git and a POSIX shell. The build downloads public dependencies and builder images. The guest requires a Linux memory filesystem and disabled swap. On Linux set SSL_CERT_FILE to the system CA bundle if /etc/ssl/cert.pem is missing.

```sh
awsdir=tools/cloudproto/aws
work=$(mktemp -d)
"$awsdir/build.sh" "$work/artifacts"
"$awsdir/check-deps.sh"
go test -mod=vendor -tags "fts5 cloudproto_docker" -race -count=1 ./tools/cloudproto/...
for component in authorizer recipient relay direct/guestinit direct identity managed guard_assets github_ingress attestation experiment; do
  (cd "$awsdir/$component" && go vet ./... && go test -race -count=1 ./...) || exit 1
done
(cd "$awsdir/authorizer" && go test -tags cloudproto_always_allow -race -count=1 ./...)
(cd "$awsdir/experiment" && go run -mod=readonly ./cmd/cloudexperiment preview)
```

The 4,000-note test connects the workstation driver, Go relay, ARM64 reader and SQLite. It uses a local S3 test server and a separate test recipient. The build script excludes the test recipient. Passing this test establishes framing, authorization flow and exact readback. It cannot establish AWS policy enforcement, isolation from a compromised host or cloud latency.

## Trust and measurement

- The workstation publishes a sealed revision and runs the trusted issuer. It must remain available when the reader fleet reaches zero. The controller tracks one generation per vault in memory. Restarting the driver requires cleanup and a new run.
- [Identity](identity.md) requires a Go Lambda decision and an independent Verified Permissions token decision. The issuer also checks local revocation. A compromised reader can access its own vault. Every user sharing that reader must be allowed to see the entire vault.
- [Attestation](ATTESTATION.md) checks the signed document, recipient, nonce and measurements. The guest proves possession of a new session secret before it receives the second signed envelope. The trusted publisher and operator can see synthetic plaintext. Exclude their compromise from any conclusions.
- The [S3 mailbox](MAILBOX_TRANSPORT.md) carries signed bootstrap messages and encrypted operations. Publish each sealed snapshot in 4 MiB objects. A cold restore must use the expected count and byte total. Warm operations still use S3 for mailbox traffic. Relay-reported timing is diagnostic, since the relay can lie.
- A cold sample starts before authorization. Report time to first search separately from time through verified note readback. Four concurrent clients queue on one ordered session per vault. Do not interpret that workload as parallel SQL execution. Compare the same fixture sizes and query shapes. Treat unanswered requests, wrong content, failed denials or cleanup errors as failed trials.
- [Managed ECS](managed/README.md) and [self-managed Firecracker](direct/README.md) use different launch mechanisms. ECS task loss establishes reader recovery only. The Firecracker trial terminates an owned host to measure recovery.

## Live prerequisites

The Go port has only been checked locally with synthetic identities, mocked AWS responses and Docker. The following operator sequence is for a future separately authorized run. It has no live verification on this version.

Use an independently verified account ID, the named Rhizome CLI profile and the experiment's US East (N. Virginia) region. Keep run IDs and inventory locally. The default preview makes no AWS calls. The forecast is a planning allowance, not a billing limit. It covers one run of each arm. Recalculate the remaining budget before any retry.

Do not run a workload until the independent cleanup guard has passed its interruption rehearsal and implementation review. Stop if the trial needs unauthorized changes to shared IAM roles or other pre-existing resources. The optional ECS compute role exception below requires explicit authorization. KMS deletion is delayed. Record pending keys and scheduled deletion dates separately from deleted resources.

## Operator sequence

The preview reports a conservative allowance for one run per runtime. Its inputs are in [the trial limits](../internal/trials/safety.go). Each arm has a two-hour deadline and reserves the last 15 minutes for teardown. The driver counts HTTP attempts including retries and payload bytes across its SDK clients. It admits up to 80,000 attempts, 8 GiB of payloads and 30 reader launches. Each Go relay has its own 12,000-request ceiling. Host bootstrap, Docker image transfers, AWS-internal operations and independent cleanup have separate cost allowances. A failed run still consumes budget.

Use an operator role in the designated test account. Confirm the account number from an independent record before setting RHIZOME_ACCOUNT_ID. Never copy login tokens into a shell command. Use a profile supported by the pinned Go SDK.

After building the artifacts above, check local prerequisites and read-only account access.

```sh
export RZM_GENPOLICY_DIR="$work/genpolicy"
"$awsdir/managed/verify_genpolicy.sh" --download --arch aarch64 --bundle-dir "$RZM_GENPOLICY_DIR"
cloud_trial() {
    (cd "$awsdir/experiment" && go run -mod=readonly ./cmd/cloudexperiment "$@" --profile rhizome --account "${RHIZOME_ACCOUNT_ID:?}")
}
cloud_trial check --runtime managed --artifacts "$work/artifacts"
cloud_trial check --runtime direct --artifacts "$work/artifacts"
```

Once the implementation review clears live trials, run one arm at a time. The run itself installs the expiry guard, rehearses independent cleanup, and verifies the private network before allowing a workload. The managed arm also requires the cleanup Lambda to stop a specific data-free reservation and observes physical retirement. A failed safety check stops that arm. Review the exit status, inventory and remaining budget before starting another arm.

```sh
umask 077
cloud_trial run --runtime managed --artifacts "$work/artifacts" > "$work/managed.jsonl"
```

If only the ECS compute service-linked role is missing and its creation is authorized, add `--allow-ecs-compute-role` to the managed check and run. This lets [ECS create its role](https://docs.aws.amazon.com/AmazonECS/latest/developerguide/using-service-linked-roles-instances.html) when it provisions a capacity provider. Record its absence before the run. Verify its removal after teardown, and only request manual deletion if this trial created it and no other providers use it in any region. The expiry Lambda cannot mutate shared roles.

After reconciliation, repeat with `--runtime direct` and a separate output file. Only compare cold samples after both search and exact note readback succeeded. The reader process reports peak RSS through database open. This excludes the guest kernel, relay, temporary filesystem and host. Guest and host timestamps are diagnostics. The trusted workstation measures complete elapsed time. The log scan covers events available at scan time in the run's two authorizer groups and cleanup group. It cannot rule out delayed log delivery or other disclosure channels.

### Recovery

An ECS instant fleet request can remain after every host and capacity provider has disappeared. Inventory uses EC2 DescribeTags followed by DescribeFleets with explicit IDs. A filtered fleet listing alone missed both requests in the live trial. The guard reports these requests without permission to delete fleets. [Deleting an instant fleet also terminates its instances](https://docs.aws.amazon.com/AWSEC2/latest/UserGuide/delete-fleet.html). Before operator removal, verify the exact run and stack tags, match each CreateFleet event to the trial hosts, and confirm every associated host has terminated. Wait for deletion and rerun the inventory. Retain the service-linked role while ECS reports internal resources still in use.

The first mutation follows creation of a private journal under `~/.local/state/rhizome/cloudproto/<run-id>.jsonl`. It records the account, region, runtime, deadline, and final inventory including KMS deletion dates when available. Keep this file private. The CLI's `starting` event also contains the run ID.

If the driver stops or cleanup fails, use the same verified account and the original run ID. Repeat cleanup to verify convergence.

```sh
cloud_trial clean --run-id "${RUN_ID:?}"
```

The expiry Lambda removes compute, storage and networking. It cannot deregister active ECS task definitions because AWS requires region-wide permission for that operation. If any remain, the guard reports them and stays armed. The operator's cleanup verifies ownership, deregisters those revisions and removes the guard stack, including the execution role used by the function. Resolve residual resources before considering the trial finished. Report pending KMS keys with their deletion dates. The [guard reference](guard_assets/README.md) describes the inventory and ownership checks.
