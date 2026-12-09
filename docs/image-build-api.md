# Notify Suparship of a new image build

After pushing an image, CI can request immediate Kargo image discovery:

```sh
curl --fail-with-body \
  -H "Authorization: Bearer $SUPARSHIP_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"repository":"ghcr.io/acme/api","tag":"abc1234"}' \
  "$SUPARSHIP_URL/api/v1/projects/api/apps/my-app/builds"
```

Use a [project API token](api-tokens.md) with the `project_admin` role for the
app's project. Tokens cannot cross project boundaries. The API also accepts
existing authenticated sessions with project administration rights.

`repository` is the exact repository name configured for CD, without a scheme,
tag, or digest (registry ports are supported). `tag` is the pushed image tag.
Push the image successfully before calling this endpoint.

The API checks the app's published Warehouse subscriptions, which contain the
resolved app/component image repositories and tag patterns from app settings.
This preserves Kargo's regex matching behavior, default patterns, and ignored
tags without independently guessing repositories from chart values. Changes to
app settings must finish GitOps synchronization before they affect callbacks.
Kargo still applies its selection strategy and other eligibility rules during
discovery.

Responses:

| Status | Meaning |
| --- | --- |
| `202` | Matching image; Warehouse refresh requested (`matched: true`, `refreshRequested: true`). |
| `200` | No action: CD disabled/direct delivery, or no matching repository/tag subscription. `reason` explains why. |
| `400` | Invalid request, missing repository/tag, unknown fields, or invalid tag. |
| `401` / `403` | Missing credentials, insufficient role, or wrong project scope. |
| `404` | App does not exist. |
| `409` | Warehouse is not provisioned yet; retry after GitOps synchronization. |
| `503` | Discovery unavailable or refresh failed; retry with exponential backoff. |

A `202` confirms a discovery request, **not a deployment**. Kargo discovers the
image and runs the existing promotion/verification pipeline, including pins and
manual promotion policies. This endpoint does not write a deployment tag, bypass
verification, or force deployment of the notified tag. Multiple builds may be
coalesced into the newest eligible Freight by Kargo.

Retries are safe: the endpoint only changes the Warehouse's
[`kargo.akuity.io/refresh` annotation](https://docs.kargo.io/user-guide/reference-docs/annotations),
never creates a Promotion directly. Repeated callbacks may request another scan;
they do not produce build-received Slack or GitHub notifications. Deployment
notifications are driven by actual CD lifecycle changes.
