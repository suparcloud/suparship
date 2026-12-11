# Continuous delivery notifications

Suparship connects Slack and GitHub once per organization. Apps inherit the
organization's destinations and can override their Slack channel and GitHub
repository in app settings. Image-build callbacks request Kargo discovery;
notifications describe subsequent CD activity. See [the image build API](image-build-api.md)
for the CI integration.

## Architecture

```mermaid
flowchart LR
  CI[CI pushes an image] --> API[Authenticated build callback]
  API --> Match{Published image rules match?}
  Match -->|Yes| Kargo[Kargo Warehouse refresh]
  Match -->|No| Ignore[Return ignored result]
  Kargo --> CD[Existing promotion and verification policies]
  CD --> Observe[Observe deployment transitions]
  Observe --> Outbox[Persist observation and pending notification]
  Outbox --> Slack[Slack failure, recovery, optional success]
  Outbox --> GitHub[Update preview PR comment]
  Outbox --> Admin[Delivery status and retry controls]
```

The build endpoint confirms discovery was requested. Observed deployment state
controls notification wording, and notification delivery never determines
whether a release succeeds. Credentials and notification destinations are
configured separately from the GitOps repository connection.

## Connect Slack

Create and install a Slack app with a bot token and the `chat:write` scope. Invite
the bot to the default channel and every app override channel. Use a channel ID
such as `C0123456789`, rather than `#deployments`; private channel IDs beginning
with `G` are also accepted. Membership avoids requiring the broader
`chat:write.public` scope. See Slack's [posting permissions and channel membership](https://docs.slack.dev/reference/methods/chat.postMessage/).

An organization administrator can configure the connection under organization
settings, **Integrations**. Enter the bot token, default channel ID, and enable
Slack. The API requires both a token and default channel before enabling it.

Leave **Also notify on successful deployments** off for an operational channel: failures and
recoveries deserve attention, while routine successful deployments can overwhelm
the people expected to act. Enable it when the channel intentionally serves as a
release activity feed. An app override is useful when a service has its own owning
team; keep the organization default as the fallback for apps without an override.

## Connect GitHub for previews

Use a GitHub token scoped to the repositories receiving preview comments. A
fine-grained personal access token with repository **Pull requests: write** can
create and update comments on pull requests. Consult GitHub's
[comment endpoint permissions](https://docs.github.com/en/rest/issues/comments#create-an-issue-comment)
when selecting your token and repository access. Suparship currently supports personal access tokens and verifies the token account
before updating its comments. GitHub App installation tokens are not supported;
Suparship does not install a GitHub App or renew installation tokens.
Rotate expiring tokens through organization settings.

Enable GitHub in organization settings and enter the token. Set a default
repository as `owner/repository` when many apps share a monorepo, or leave it empty
and configure each app's repository. URLs such as
`https://github.com/acme/api` are not accepted. The repository must be accessible
to the configured token. These credentials are independent of GitOps repository
credentials.

Supply the numeric `pullRequest` when creating a preview through
`POST /api/v1/projects/{project}/apps/{app}/previews`. The saved PR number connects
that preview's subsequent lifecycle updates to its source pull request; Suparship
does not infer a PR from its environment name or image tag. With no PR number, GitHub notifications are skipped. A preview with a PR number
requires an effective repository; if it is missing, delivery is retried and
eventually appears as failed in delivery status. Only previews generate GitHub
comments; stable CD updates go to Slack.

## Organization API

Both endpoints require an authenticated organization administrator:

- `GET /api/v1/org/integrations`
- `PUT /api/v1/org/integrations`

Project API tokens cannot administer organization integrations. Use an
administrator's authenticated session for this setup.

Example PUT body:

```json
{
  "slack": {
    "enabled": true,
    "defaultChannel": "C0123456789",
    "notifyOnSuccess": false,
    "botToken": "<Slack bot token>"
  },
  "github": {
    "enabled": true,
    "defaultRepository": "acme/platform",
    "token": "<GitHub token>"
  }
}
```

PUT preserves an omitted provider. A supplied provider object replaces its
non-secret settings. Omit `botToken` or `token` to preserve a saved token. Send an
empty string to clear that token while disabling its integration. Tokens are
write-only: GET and successful PUT responses contain `tokenConfigured` under
each provider and never return token values. `tokenConfigured` reports a saved
reference (or an unmigrated legacy credential), not verified backend/provider
connectivity or permission.

Example response:

```json
{
  "slack": {
    "enabled": true,
    "defaultChannel": "C0123456789",
    "notifyOnSuccess": false,
    "tokenConfigured": true
  },
  "github": {
    "enabled": true,
    "defaultRepository": "acme/platform",
    "tokenConfigured": true
  }
}
```

Credentials are saved through the organization's selected secret backend, using
Suparship's platform credential store. Organization configuration contains only
destinations, preferences, and internal credential references. References are not
accepted from or exposed to API clients. Rotations save a new immutable backend
item before updating the reference, so a failed settings write leaves the previous
credential intact. Clearing a token removes its active reference; it does not
revoke the token at Slack/GitHub or delete historical backend items. Revoke old
provider tokens and apply your backend's retention policy when appropriate.

If the selected backend is unavailable, credential writes and referenced reads
fail without falling back to a Kubernetes Secret. Saved-reference status remains
available in settings so administrators can repair or rotate credentials. When
changing secret backends, migrate the integration credential items together with
other platform credentials or supply replacement tokens in the new backend.

For installations upgrading from the initial integration implementation, the old
`suparship-system/suparship-org-integrations` Secret is read only when a provider
has no backend reference and migration has not completed. The next settings save
migrates both existing tokens to the selected backend before persisting the new
references and migration marker. Only then is the old Secret removed, conditional
on its unchanged resource version. If cleanup fails, a warning is logged and a
later settings save retries cleanup; the migrated configuration never falls back
to the leftover Secret. Backend access, encryption at rest, and retention follow
the configured secret backend. The notifications client uses fixed
`slack.com` and `api.github.com` endpoints; GitHub Enterprise Server URLs and Slack
incoming webhooks are not supported by these settings.

Invalid settings return `422`; invalid JSON returns `400`; unavailable
credential storage returns `503`. Saving settings does not post a test message.

## App destinations

App creation and `PATCH /api/v1/projects/{project}/apps/{app}` accept these
optional top-level fields; app detail responses return them:

```json
{
  "slackChannel": "C0987654321",
  "githubRepository": "acme/payments"
}
```

Omit a field in PATCH to preserve it. Set it to `""` to inherit the organization
default. App-only destination edits save settings without publishing GitOps
changes or redeploying workloads. App overrides do not enable an organization
integration that is disabled and do not supply separate credentials.

## Alerting practices

Choose channels with an identifiable owner and make the default an operational
channel whose members can investigate CD failures. Keep routine success updates
opt-in. Recovery updates should close a failure's lifecycle rather than announce
every healthy poll. Avoid parallel CI scripts posting the same deployment event:
the build callback is an input to discovery, not proof that deployment completed.

Preview feedback belongs on its PR, where reviewers can find the current
status and URL without searching an organization-wide release feed. Use one
updated comment for a preview's lifecycle rather than a new comment on each
poll. Grant provider tokens access only to the channels and repositories needed,
and update channel/repository settings when ownership changes.

Delivery is independent of deployment: a provider outage must not fail or block
a release. Monitor Suparship's notification-delivery warnings as well as the CD
pipeline itself. Slack and PR comments complement operational monitoring; they
are not a replacement for an on-call paging system.

## Inspect and retry delivery

Organization administrators can inspect `GET /api/v1/org/integrations/delivery`:

```json
{"pending": 2, "failed": 1, "lastError": "Notification delivery failed; check provider permissions and Suparship logs."}
```

`pending` counts queued items still eligible for automatic retry; `failed` counts
items that exhausted their retry budget. An error summary contains no provider
response body or credentials. After fixing credentials, channel membership, or
repository permissions, use `POST /api/v1/org/integrations/delivery/retry` to reset
failed items for the next delivery pass. This endpoint requires no request body
and returns the updated delivery counts. It schedules retries rather than waiting
for the providers to accept messages. Organization settings also exposes delivery
status and a retry action.

## Delivery behavior and limits

A separate 30-second reconciler observes Kargo stages and runtime health for
previews and direct-delivery apps. Disabling automatic promotion does not disable
notifications. Healthy initial stage observations establish a baseline; an
existing failure still alerts after the configured reconciliation grace period (10 minutes by default).
Health degradation, a stage issue, or an active release waiting for health must
persist for the configured delay before Slack escalation. Progressing workloads and active
releases with unknown health are included, so a deployment cannot remain stuck
silently. Idle stages waiting for their first build or approval do not start a
rollout timer. Explicit terminal failed/errored promotion phases alert immediately.

Set the organization default in **Organization settings → Deployment notifications →
Default deployment alert delay (minutes)**. In an app's **Deployment notifications**
settings, set **Deployment alert delay override (minutes)** for apps that need a
shorter or longer rollout window. Clear the app field to inherit the organization
setting. Values are whole minutes from 1 to 1440. These settings do not trigger a
deployment. Explicit terminal promotion failures still alert immediately.

The API field is `slack.deploymentAlertDelayMinutes` on `/org/integrations` and
`deploymentAlertDelayMinutes` on app create/update/detail requests and responses.
Omitting it on update preserves the saved setting. Sending `0` resets the app to
organization inheritance, or resets the organization to the built-in 10-minute
default. Existing installations require no migration. Changes to the delay apply
to subsequent observations using the existing rollout start time.

The timer starts when Suparship first observes the unhealthy rollout, survives
server restarts, and resets on confirmed health or a newly observed release.
Changing phase or issue text within the same rollout does not restart it. Slack
stays quiet during normal reconciliation; GitHub preview comments describe the
pending deployment. Escalations include elapsed time, stage/workload status,
available issue details, and troubleshooting steps. Runtime diagnostics include
suggested fixes when available. Details are bounded; the full diagnostic remains
in Suparship. An unchanged problem alerts once. Unknown or progressing states do
not resolve an earlier alert. A recovery requires confirmed healthy state and a
previously acknowledged Slack failure message. Successful deployment updates are
opt-in; publishing manifests and accepting a build callback never claim that a
release is healthy.

Observations and queued transitions are stored atomically in the
`suparship-system/suparship-cd-notifications` ConfigMap. Pending events coalesce
by app/environment; one successor waits behind an in-flight event, so newer
updates do not race an earlier send. Claims carry a 45-second persisted lease,
allowing other replicas to recover interrupted work. Each provider's successful
acknowledgment is checkpointed separately. This preserves deduplication and
pending delivery across server restarts without repeatedly sending an unchanged
status. Removed environments are pruned only after successful enumeration.

Slack sends are spaced at least one second apart per channel across workers.
Provider calls have timeouts; throttling honors `Retry-After`, transient server
errors receive a bounded immediate retry, and the outbox retries failures with
backoff. After five delivery attempts, the item remains failed for administrator
inspection and explicit retry. A GitHub preview uses a persistent comment marker
and edits the same comment as its status changes. Initial preview observations
also refresh that comment, including when integration is enabled after creation.

Delivery is **at least once**, not exactly once: a process crash after a provider
accepts a message but before its checkpoint is saved can duplicate a Slack
message. GitHub comment updates are idempotent, but a crash during initial comment
creation has a similar recovery window. The bounded outbox holds 128 app/environment
items (plus one coalesced successor each); observed history holds 2,048 current
environments. When full, observed transitions remain unadvanced for a later scan;
a lifecycle enqueue failure is logged and does not roll back the deployment.
Provider response bodies, raw diagnostic messages, and credentials are never
included in delivery errors or messages. Notifications complement monitoring and
are not guaranteed paging or a complete deployment event archive.

## Threaded Slack messages

Slack notifications use a branded Block Kit card with the Suparship logo,
status emojis, app/environment fields, plain-text diagnostics, and links. The
logo is a publicly accessible, pinned copy of the repository's logo asset;
image rejection falls back to the same card without the image. This does not
change the installed bot's avatar or require `chat:write.customize`.

Each deployment incident/release context or configuration rollout gets its own
thread per app, environment, and configured channel. Follow-up transitions reply
under the original message and refresh its opening summary with the latest
status. Failures broadcast their reply to the channel; ordinary completion and
recovery stay in the thread. When success notifications are disabled, a completed
configuration rollout updates an existing summary silently, without creating a
new message. Existing notification thresholds and channel overrides still apply.

Parent timestamps and reply checkpoints are persisted with the outbox. If a
summary update fails after its reply was posted, retry updates only the summary.
Deleted parents are discarded and a fresh thread is created on retry. A channel
change starts a new thread in the new destination; a partially delivered event
finishes updating its original parent. Thread history is bounded to 512 entries
and retained for up to 30 days of inactivity. Older/evicted contexts start fresh.
The at-least-once delivery caveat above still applies to a crash between posting
and persisting Slack's response.

Messages use `chat.postMessage` for parents/replies and `chat.update` for the
opening summary, both with the existing `chat:write` scope. See Slack's
[thread and broadcast behavior](https://docs.slack.dev/reference/methods/chat.postMessage/)
and [message update API](https://docs.slack.dev/reference/methods/chat.update/).

### Initiating user

Slack summaries and replies include **Initiated by**, using the authenticated
Suparship username (including email-based usernames). Background actions without
an authenticated session display **System**. Attribution is persisted with the
rollout and retained on failure, completion, recovery, and summary updates.
Configuration saves by different users are not coalesced into one rollout.
Metadata-only app edits do not start configuration rollout notifications.

Manual promotions and redeploys are correlated with the Kargo promotion identity,
including failures before the target freight becomes current. Store-only
promotions use the target release. Attribution records are bounded to 512 entries
and retained for 30 days; older notifications created before attribution was
available fall back to System.
