# Shipnotes configuration ownership rehearsal

This operator workflow transfers desired configuration for one existing App at a time. It leaves Argo CD, Kargo, Git, environment instances, vault item identities and source authorization in place. The staged Project and ordered Services live in project.json beside app.json in one Kubernetes ConfigMap. A single resourceVersion update changes both representations. The Classic projection retains the latest configuration for rollback. The separate project import command remains a shadow inventory.

## Preconditions

Use the transition build for every Suparship replica. Stop older CLI writers and external automation. Drain reviews, releases and in-flight writes. Block independent edits to the organization, project, environment records, referenced secrets and Git branches during transfer. The application ConfigMap update cannot transact with those other resources. Confirm that duplicating configuration fits the ConfigMap size limit and that its readers are authorized.

Only use this workflow in a controlled rehearsal. The workspace header selects a write adapter after the existing role check. It grants no privileges and cannot prove which client sent a request. An older binary or direct Kubernetes client can bypass the application checks.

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

Verify Classic sees four replicas on east. Repeat the migration and restore the original three through the workspace. Roll back again. This reverses ownership independently of the release.

## Evidence

Fetch the deployed main, shipnotes-staging and shipnotes-prod commits into a trusted local demo GitOps checkout. Snapshot immediately before and after each transfer, with no edits between snapshots.

```sh
python3 hack/dev/shipnotes-transition-proof.py "$GITOPS_CLONE" "$EAST_KUBECONFIG" > before.json
# Perform the reviewed transfer and repeat the snapshot as after.json
diff -u before.json after.json
```

The script checks Argo health and sync, fingerprints nine Helm renders from deployed Git revisions, and compares UIDs and configuration fingerprints of the applications and live Deployments, Services, PVCs, ConfigMaps and Secrets. Keep the snapshots private. They contain hashes of Kubernetes Secret data. The script does not fetch 1Password credentials. Independently verify ESO readiness, access, rotation and item ownership for deployments with external references.

If a publication marker survives a crash, keep writes frozen. Reconcile the actual Git revision, approvals, controller status, replica counts and both projections before any administrative repair. There is no automatic stale-marker expiry. The planner compares built-in role resolution and token metadata. External authorizers, cross-project stacks and vault rekeying require separate proof.
