# Storage for project previews

Configure **public-uploads → Configure Service → Settings → Preview storage** on the service using the `persistent-volume-claim` template. Project administrators choose one strategy for all consumers. **Disabled** blocks new previews that require the resource. Existing leases keep their policy. Recreate a preview to change its storage.

For example, if `web`, `worker` and `scheduler` reference `public-uploads`, a preview of `web` and `worker` uses one claim. Each service keeps its own mount path. The scheduler stays out of the preview. Selecting no consumers creates no claim. The PVC service itself is excluded from workload selection.

| Strategy | Inputs | Lifecycle |
|---|---|---|
| Empty volume | Dynamic storage class and capacity | Fresh ReadWriteOnce claim per PVC service and PR |
| Isolated directory | EFS or NFS CSI class and capacity | New ReadWriteMany claim with a private directory per PVC service and PR |
| Shared read-only | Preview namespace and approved RWX claim | Reuses a dataset across PRs with both the volume and mount marked read-only |
| Shared read-write | Preview namespace and explicit RWX write approval | All consumers can modify the same dataset |

In **Projects → Previews → Create preview**, check **Storage dependencies** below the workload selection. Each row lists the PVC, strategy and consuming workloads. Changing the selection or base environment updates the list for new previews. Entering an existing preview name shows the storage saved on that lease.

Check **Used by** on the PVC and **Inherited preview storage** on each workload for the selected environment. Discovery reads top-level `volumes[].persistentVolumeClaim.claimName` and matching `volumeMounts[].name` from component values, base environment overrides and preview overrides. The claim must match the PVC service name or its explicit `claimName`, `fullnameOverride` or `name` value. For example, a workload can use

```yaml
volumes:
  - name: files
    persistentVolumeClaim:
      claimName: public-uploads
volumeMounts:
  - name: files
    mountPath: /app/uploads
```

Set references explicitly in workload values. Chart-internal templates, platform-only defaults and live cluster mounts are outside discovery. Review unrelated volumes before deploying PR code. Workload policies from earlier builds must be configured on the PVC for new previews.

## Fresh volumes and private directories

Use a trusted dynamic StorageClass with reclaim policy `Delete`. The default preview namespace pattern works. No storage service, source claim or database needs to be deployed. RWO volumes must be schedulable on one node. For EBS, use a standard dynamic class such as `gp3` if installed. SuparShip does not copy data from a source volume.

For isolated directories, select one of the following classes on the target cluster.

- [EFS CSI](https://github.com/kubernetes-sigs/aws-efs-csi-driver/blob/master/docs/parameters.md) with `provisioningMode: efs-ap`, unique directories enabled and access point reuse disabled. Use a dedicated preview base path. Configure access-point root cleanup in the driver if the backing data should be removed.
- [NFS CSI](https://github.com/kubernetes-csi/csi-driver-nfs/blob/master/docs/driver-parameters.md) with a dedicated preview export and the default unique directory or `subDir: "${pv.metadata.name}"`. Check the driver's deletion policy before relying on physical directory removal.

A lease keeps the same claim across redeploys. A new lease generates a new claim even for the same PR. The GitOps preview platform application owns generated claims and prunes them at teardown. Check the actual CSI deletion policy and provider for retained data. No cleanup process mounts the parent share or recursively deletes folders.

## Provision shared storage through GitOps

A preview with a shared mount defaults to `{app}-previews`. Other previews keep the per-PR default. An explicit project pattern takes precedence and must resolve to a dedicated, stable namespace for shared storage. For example, `crm-v2` with a shared mount uses `crm-v2-previews`. Workloads sharing a namespace need PR-specific resource names and admission policies that limit claim access.

1. Verify the staging PVC is Bound, ReadWriteMany and backed by test data. An organization administrator can approve the **source PV** from the service drawer if the registered cluster credential can patch that PV. Scope Kubernetes patch permission to the intended PV using `resourceNames`. Alternatively, a cluster administrator can set `suparship.io/preview-owner` to the exact project/app pair and `suparship.io/preview-access` to `ro` or `rw`. Protect those annotations. A writable preview can change the original files.
2. On the PVC service open **Configure Service → Settings → Preview storage**. Choose shared access, then **Binding → Provision via GitOps from staging**. Review the detected claim, driver, size and destination. Review the cluster and source PV. Explicitly confirm writes for read-write mode and select **Approve and save preview storage** if prompted. SuparShip records the approving username on the PV. Project admins and API tokens cannot grant approval. Approval persists if the subsequent GitOps publish fails. Retry saving after correcting the publish error. The selected environment must also be the preview base.
3. Argo CD syncs an AppProject and Application from `_infra`. The Application uses `CreateNamespace=true` and applies a static Retain PV and prebound PVC from `_preview-infrastructure`. Wait for **Bound** in Settings. Preview creation waits up to ten seconds for the claim and blocks publication if it is still pending. Check the Application named after the destination claim and retry.
4. Create the preview with the consuming services selected. Expiry and policy changes leave the binding in place. To retire access, remove the independent GitOps Application and project, then retire only the unused preview PVC and PV after checking all consumers. Never delete the shared EFS access point during preview cleanup. Removing source approval alone does not revoke a provisioned mount.

The workload cluster credential needs get access to PVs and PVCs. Argo CD needs access to create the namespace, PV and PVC. Shared EFS previews reuse the approved source PV’s exact CSI handle and mount options. Both `fs-…::fsap-…` and `efs:fs-…::fsap-…` are supported. SuparShip makes no AWS API calls for these bindings. Before approval, verify that the access point is scoped to the intended test directory and that the driver can mount both claims on the same node. The preview PV uses Retain. Deleting the source access point can still break preview mounts. New bindings use a different PV name from older dedicated access point bindings so existing leases can finish.

Azure Files supports whole SMB shares with a node-stage secret reference in the source namespace. Git contains the reference only. Native NFS requires a dedicated export. Use the manual option below for other configurations.

## Use an existing preview claim

Set the project's preview namespace pattern to `{project}-previews` for a shared source scope, or `{project}-{app}-previews` for separate namespaces per backing app. Ensure workload names include the PR identifier. Each cluster needs the destination namespace before provisioning the binding.

A pod can only use a PVC in its own namespace. Create a separate static PV and PVC against the approved network storage. An administrator can generate both using [shared-storage.py](../examples/previews/shared-storage.py). The script prints JSON for review and has no cluster credentials. Use the owner shown in Configure Service → Settings, for example `demo/payments`. Keep this infrastructure outside the PR resource tree.

```sh
python3 examples/previews/shared-storage.py \
  --namespace demo-previews --claim assets --capacity 10Gi --owner demo/payments \
  nfs --server files.internal --export /fixtures > preview-assets.json

# Review the file and current cluster context first.
kubectl create -f preview-assets.json
kubectl -n demo-previews get pvc assets
```

For other backends replace the provider arguments with one of the following.

- EFS — `efs --filesystem fs-12345678 --access-point fsap-0123456789abcdef0`. Use the approved access point ID. The automatic flow preserves the exact source handle including its optional type prefix.
- [Azure Files](https://github.com/kubernetes-sigs/azurefile-csi-driver/blob/master/docs/driver-parameters.md) — `azure-files --resource-group demo --account demostorage --share fixtures --secret preview-smb`. Provide the SMB credentials separately in the preview namespace. No source Secret is copied.

The generator defaults to read-only and sets `Retain`. Use `--writable` before the provider name only for dedicated test data. Protect the source storage lifecycle separately. Deleting a dynamically provisioned source volume may destroy its backing data even if a secondary PV uses Retain.

SuparShip verifies a bound RWX filesystem claim in the resolved namespace. Existing platform-owned claims can be approved with the annotations `suparship.io/preview-owner: demo/payments` and `suparship.io/preview-access: ro` or `rw`. Restrict who can edit these annotations. Enforce storage permissions at the provider and restrict workload admission in shared namespaces. The annotations govern this configuration workflow and do not prevent arbitrary charts from requesting other claims.

The control plane needs only `get` on StorageClasses, PVs and PVCs for validation. Grant those reads to the corresponding remote workload-cluster credential too. The preview GitOps application needs permission to create and prune PVCs. Shared claims are never included in the generated PR manifests.

## API

Project administrators can POST to `/api/v2/projects/{projectID}/preview-storage` with the PVC service name and one policy. An empty list disables preview storage.

```json
{
  "service": "public-uploads",
  "mounts": [
    {"mode":"isolated-directory","storageClass":"preview-efs","size":"5Gi"}
  ]
}
```

For automatic provisioning use `{"service":"public-uploads","mounts":[{"mode":"shared-read-only","sourceEnv":"staging"}]}`. Writable provisioning requires top-level `"approveWrites":true`.

For manual shared read-only access use `{"mode":"shared-read-only","namespace":"demo-previews","claim":"assets"}` as the policy.

The writable mode is `shared-read-write`. Developer preview commands cannot override mount policy. Inspect `lease.storage` in the project preview response to see the effective configuration. This feature covers project preview leases, not legacy stack batch requests.
