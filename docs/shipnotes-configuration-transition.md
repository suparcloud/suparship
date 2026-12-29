# Shipnotes configuration ownership rehearsal

The configuration-only CLI workflow below transfers desired configuration for one existing App at a time. It leaves Argo CD, Kargo, Git, environment instances, vault item identities and source authorization in place. The staged Project and ordered Services live in project.json beside app.json in one Kubernetes ConfigMap. A single resourceVersion update changes both representations. The Classic projection retains the latest configuration for rollback. The separate project import command remains a shadow inventory.

## Preconditions

Use the transition build for every Suparship replica. Stop older CLI writers and external automation. Drain reviews, releases and in-flight writes. Block independent edits to the organization, project, environment records, referenced secrets and Git branches during transfer. The application ConfigMap update cannot transact with those other resources. Confirm that duplicating configuration fits the ConfigMap size limit and that its readers are authorized.

Only use this workflow in a controlled rehearsal. The workspace header selects a write adapter after the existing role check. It grants no privileges and cannot prove which client sent a request. An older binary or direct Kubernetes client can bypass the application checks.

## Move the GitOps layout from the UI

An organization admin can open **Migrate to project** from the project's **Settings** tab. The **Target project name** defaults to the application name. To change it, enter a lowercase DNS label and select **Review migration**. Check the new path, services, environments, blockers and branches before confirming. The target stays fixed during transfer and after activation. Rollback restores the original application name and paths. A review expires when a source revision or affected Git branch changes. Direct-delivery applications require separate verification. The Git server must support atomic pushes to all listed branches.

With the default name, the Shipnotes move replaces `envs/<env>/demo/shipnotes/components/<service>/values.yaml` with `envs/<env>/shipnotes/services/<service>/values.yaml`. Cluster overrides retain their `_clusters/<cluster>/` prefix. Standalone apps use their application name as the service name. The publisher writes project metadata and a layout marker, updates generated references and requests Kargo health checks. Existing workload names, namespaces and secret references remain stable. Preview trees and immutable release history retain their previous layout. Review any separately configured change-review paths before resuming edits.

Wait for all Argo applications and Kargo stages to be healthy before editing. If a dedicated AppProject is active, restore the original Argo CD identity first. Use **Restore original configuration owner** in the same dialog to move current values back and restore Classic writes. If interrupted, inspect the branch heads and re-open the dialog after the two-minute transfer lease expires. Resolve missing Kargo health checks before resuming releases. Git and Kubernetes commit separately. The application stays staged if the second step fails. Use this dialog for both directions of a GitOps transfer.


## Per-service Argo CD ownership

Open **Settings → Migrate to project** and review the target and branches.

- For a Classic composed application, confirm migration. For a native project with grouped stateless services, choose **Separate service Applications**. Both actions create a dedicated AppProject when the target differs from the source scope and is not the reserved name `default`.
- For an existing project with separate Applications, choose **Use dedicated AppProject**. This changes Argo CD ownership without moving service values. For example, the frontend of `voiceai/telephony` becomes `telephony-staging-aks-01-scus-frontend` in AppProject `telephony`.
- Choose **Restore original Argo CD identity** to return to the previous AppProject and Application names while retaining service editing. Wait for the transfer to complete before choosing **Restore shared Applications** or **Restore original configuration owner**.

The publisher derives the dedicated project's source repositories and exact server and namespace pairs from service manifests. It checks ownership before publishing and waits for the AppProject to exist before replacing Applications. Resolve name collisions before proceeding. Never delete a conflicting project to force migration.

Shipnotes has nine service Applications across three targets. Each keeps its Helm release, destination and values reference. Database pruning remains disabled. The three shared platform Applications stay in the original AppProject under their existing ApplicationSets. Source authorization and Classic lookup labels stay unchanged.

The publisher first commits a pause for the retiring Applications, disables automated sync and removes the cascading deletion finalizer. It checks live ownership and waits for reconciliation to stop before publishing the replacement manifests. Keep the parent Applications running. If a transfer stops during the pause, resolve the reported conflict and retry the same reviewed operation after the write lease expires. Do not manually delete the old Applications.

For Argo CD annotation tracking, the handoff checks the complete `argocd.argoproj.io/tracking-id` on each retiring and replacement Application. For example, `staging-composed:argoproj.io/Application:argocd/demo-shipnotes-staging-cluster` identifies the staging parent and its child. Label-only installations use `argocd.argoproj.io/instance`. When both are present they must agree. If a previous build paused a split because it could not recognize annotation tracking, deploy the fixed build, wait for the transfer lease to expire and retry **Separate service Applications**. Leave the pause commit in place.

The topology change keeps native values paths and release branch heads intact. Verify every new Application is Synced and Healthy and check the Kargo Stage health targets. Kargo still coordinates the project snapshot. A single-service promotion changes only the selected image bindings while checking the entire release.

Choose **Restore shared Applications** to recombine the stateless sources in their original order and keep native editing. **Restore original configuration owner** additionally moves current values back to the Classic layout. Application UIDs change during replacement. Compare workload and PVC UIDs, service identities and Helm output before and after each transfer.

## Operator workflow

Run a plan before **each** action and inspect the inventory, access comparison, owner, publication marker and blockers. Supply that plan's review digest to one command. The digest covers the current context, application revision and observed dependency versions. Repeating a command with an obsolete review fails. After an interrupted request, read the owner again before deciding whether to retry.

```sh
suparship --context kind-suparship-dev project transition demo shipnotes plan
suparship --context kind-suparship-dev project transition demo shipnotes stage --review "$PLAN_REVIEW"
suparship --context kind-suparship-dev project transition demo shipnotes plan
suparship --context kind-suparship-dev project transition demo shipnotes activate --review "$STAGED_REVIEW"
```

Staging freezes configuration edits. A dependency change requires rolling back staging and reviewing again. Activation allows the workspace to update the service bundle through the existing authorized publisher. Classic reads remain available. A normal Classic configuration PATCH receives HTTP 409. The controller continues using the original deployment identities. Never switch back by deleting project.json by hand.

On the API service, select staging and edit only shipnotes-east. Record the original overrides. Change replicaCount from 3 to 4. Wait for publication, Kargo success, Argo sync and readiness. Confirm staging-cluster and prod-cluster stay at two API replicas. Check the database PVC UIDs.

```sh
suparship --context kind-suparship-dev project transition demo shipnotes plan
suparship --context kind-suparship-dev project transition demo shipnotes rollback --review "$ACTIVE_REVIEW"
```

Verify the original API reports four replicas on east. Repeat the migration and restore the original three through the workspace. Roll back again. This reverses ownership independently of the release.

## Evidence

Fetch the deployed main, shipnotes-staging and shipnotes-prod commits into a trusted local demo GitOps checkout. Snapshot immediately before and after each transfer, with no edits between snapshots.

```sh
python3 hack/dev/shipnotes-transition-proof.py "$GITOPS_CLONE" "$EAST_KUBECONFIG" > before.json
# Perform the reviewed transfer and repeat the snapshot as after.json
diff -u before.json after.json
```

The script checks Argo health and sync, fingerprints nine Helm renders from deployed Git revisions, and compares UIDs and configuration fingerprints of the applications and live Deployments, Services, PVCs, ConfigMaps and Secrets. Keep the snapshots private. They contain hashes of Kubernetes Secret data. The script does not fetch 1Password credentials. Independently verify ESO readiness, access, rotation and item ownership for deployments with external references.

If a publication marker survives a crash, keep writes frozen. Reconcile the actual Git revision, approvals, controller status, replica counts and both projections before any administrative repair. There is no automatic stale-marker expiry. The planner compares built-in role resolution and token metadata. External authorizers, cross-project stacks and vault rekeying require separate proof.
