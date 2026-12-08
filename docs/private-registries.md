# Private container registries

Settings → Private Registries manages an ordered list of registry hosts. The
existing single registry appears first with ID `default`; its URL, username,
Secret reference, expiry, environments and TLS setting are preserved. Adding
another registry does not replace it. IDs remain stable when entries are removed.

The list API is `GET /api/v1/registries` and `PUT /api/v1/registries`, with a
`{"registries": [...]}` body. PUT replaces the entire list; an empty array removes
all entries. The legacy `/api/v1/registry/config` endpoint reads or updates only
the first entry, preserving the rest. Registry endpoints require an org admin.

## Authentication options

| Provider | `authMode` | Identity and credentials |
| --- | --- | --- |
| Any | `basic` (default) | Username plus password/token, or existing password / Docker config Secret |
| ECR | `accessKey` | `awsAccessKeyID`, `awsSecretAccessKey`, optional `awsSessionToken`; also set `awsRegion` |
| ECR | `iamRole` | `roleArn`, `awsRegion`, optional `externalId`; source credentials from Suparship's AWS credential chain or an explicit access-key Secret |
| ECR | `suparshipWorkloadIdentity` | Suparship's EKS Pod Identity or IRSA; set `awsRegion` |
| ECR | `workloadIdentity` | Kargo's EKS Pod Identity or IRSA; no managed Kargo credential Secret |
| ACR | `servicePrincipal` | `clientId` plus `clientSecret` |
| ACR | `managedIdentity` | Suparship's Azure managed identity; optional user-assigned `clientId` |
| ACR | `suparshipWorkloadIdentity` | Azure Workload Identity on Suparship's pod; optional `clientId` override |
| ACR | `workloadIdentity` | Azure Workload Identity on Kargo; requires a Kargo release supporting ACR identity |

For ECR, use the private registry hostname, such as
`123456789012.dkr.ecr.us-east-1.amazonaws.com`. For ACR, use an `azurecr.io`
hostname. Cloud registries always verify TLS. Generic registries accept a host
and optional port, without a URL scheme or repository path.

Credentials entered in the UI/API are write-only and stored in the **configured
platform secret backend**: Kubernetes, 1Password, or HashiCorp Vault. Each registry
uses a separate platform item named `platform.registry-<id>` in the global vault.
These items are separate from application/shared secret items and are never folded
into application environment secrets. The existing global-vault access policy
still applies; this is item separation, not a separate vault permission boundary.
For Kubernetes the vault is the `suparship-secrets-global` namespace; for
1Password it is the configured global vault; for Vault it is the global path in
the configured KV mount.

The ConfigMap/API stores only `credentialRef: registry-<id>` plus non-secret
settings. Credentials are held in a single concealed `credentials` field as a
JSON-encoded byte map, so rotating a credential replaces the entire set, including
removing any omitted AWS session token. No credential values are returned by the
API. An entry can submit `credentials: {"password": "..."}` or the cloud keys
listed above. Supply both access-key fields when rotating AWS credentials. Blank
credential fields preserve the saved reference.

Existing `authSecretRef` values remain readable for backward compatibility. When
saved, those referenced Kubernetes Secrets are copied into the configured backend
and the registry switches to `credentialRef`. The originals are retained for
recovery; remove them separately once migration is verified. If the backend is
unavailable, saving fails and the persisted registry configuration is unchanged.
There is no automatic fallback to Kubernetes for either platform-credential reads
or writes. Removing a registry removes its managed Kargo credentials; backend
source items are retained for recovery.

Changing the selected backend does not move credentials automatically. Save legacy
registry references first, then use `suparship secrets migrate --from ... --to ...`
before switching backends. Registry platform items are included in the `global`
and `all` migration scopes. Alternatively, re-enter credentials in the new backend.

## Cloud setup and renewal

Grant ECR identities `ecr:GetAuthorizationToken` and the repository read
permissions needed by Kargo. Explicit IAM roles must trust Suparship's source
identity, which must be allowed to call `sts:AssumeRole`. An optional external ID
is included in that call. IRSA requires a service-account role annotation and
trust policy; EKS Pod Identity requires an association for the relevant service
account. Hosting on AWS alone does not grant registry access.

For Azure, grant registry pull permissions (for example `AcrPull` on a registry
using registry-level RBAC). A service principal authenticates with its application
ID and client secret. Managed identity uses Suparship's assigned Azure identity.
Azure Workload Identity requires a federated identity credential for the service
account, its client-ID annotation, and the `azure.workload.identity/use: "true"`
pod label. Choose the Suparship workload-identity mode when Kargo does not support
native ACR identity. These modes currently target Azure's public cloud.

Suparship reads source credentials from the configured backend and provisions a
separate, host-scoped runtime Secret in every Kargo project. These runtime copies
are required by Kargo; they are not the authoritative credential store. It refreshes credentials at startup, on config save/app publish, and
every five minutes. ECR access keys without a session token are handed to Kargo,
which renews its own authorization token. Explicit IAM roles, temporary AWS
credentials, Suparship workload identity, and Azure managed identity are exchanged
for registry tokens by Suparship. A transient refresh failure retains the last
working Kargo Secret and is retried. Source session tokens and service-principal
secrets still need rotation before their own expiration.

Kargo workload-identity mode deliberately removes Suparship-managed matching
Secrets, allowing Kargo to use its identity. Other matching Secrets installed by
operators may still take precedence. Cloud identities and permissions are not
created automatically. Credential-health status checks configuration and Secret
or backend-item availability; it is not proof of live cloud access. Save responses include warnings
when Kargo credential reconciliation fails; details are in the server logs.

These credentials support Kargo image discovery. Workload-cluster image pulls
still require the cluster's own registry access / imagePullSecrets; Kargo's
identity does not grant kubelets access. Existing environment metadata is retained.

## Helm and backup

The `registries` Helm value accepts the same ordered entries (without inline
credentials), including `credentialRef` for an existing platform backend item. When nonempty it takes precedence over the legacy `registry`
section. The chart seeds configuration only when its ConfigMap does not already
exist. Export includes all registry settings and references. Backend credential values
are not embedded in Helm exports: back up the selected backend separately or use
the secret migration command. Sealed-secret exports still include legacy
`authSecretRef` Secrets.

```yaml
registries:
  - id: default
    enabled: true
    url: ghcr.io
    username: robot
    authSecretRef: existing-registry-secret
  - id: aws-production
    enabled: true
    provider: ecr
    url: 123456789012.dkr.ecr.us-east-1.amazonaws.com
    authMode: suparshipWorkloadIdentity
    awsRegion: us-east-1
```

Provider references:
[Kargo credentials](https://docs.kargo.io/user-guide/security/managing-secrets),
[Kargo ambient identity](https://main.docs.kargo.io/operator-guide/security/ambient-credentials),
[ACR token exchange](https://github.com/Azure/acr/blob/main/docs/AAD-OAuth.md).
