# Project preview workflows

Open **Project → Previews → Trigger a project preview from CI** to copy a workflow and the project URL. The UI embeds the same files linked here.

| Platform | Install | Start | Remove early |
|---|---|---|---|
| [GitHub Actions](../../ui/src/workflows/github.yml) | `.github/workflows/suparship-preview.yml` | PR comment | `/preview destroy` or close the PR |
| [GitLab CI](../../ui/src/workflows/gitlab.yml) | `.gitlab/suparship-preview.yml` | Run `suparship_deploy` | Run `suparship_stop` |
| [Gitea Actions](../../ui/src/workflows/gitea.yml) | `.gitea/workflows/suparship-preview.yml` | Dispatch with `deploy` | Dispatch with `destroy` |

## Setup

1. Enable project previews and check which services are eligible. The preview inherits its base environment's configuration and secrets. Only deploy trusted changes.
2. Publish the selected images with the full source commit SHA as the tag. These workflows assume the images already exist. One tag applies to every selected service.
3. Set the CI variable `SUPARSHIP_PREVIEW_URL` to the full URL shown in the project, ending in `/api/v2/projects/{projectID}/previews`. Do not include a trailing slash.
4. Store a [Developer token](../../docs/api-tokens.md) for the source project as the masked secret `SUPARSHIP_TOKEN`. Use a separate token per repository. Only expose it to trusted pipeline definitions and runners.
5. Check the job result, then verify service health and expiry in the project. API acceptance means deployment was requested. SuparShip enforces the [shared lease](../../docs/previews.md#shared-preview-leases) even when the CI runner is offline.

All three samples request asynchronous execution, poll the returned task URL for up to ten minutes and retry transient status reads. Update existing workflow copies to get this behavior.

## GitHub Actions

Install on the default branch. Use a standalone comment on an open, same-repository PR. Only collaborators with write access or higher can run commands. Keep PR checkout and build steps out of this privileged workflow.

| Comment | Result |
|---|---|
| `/preview` | Deploy the service named by the optional `SUPARSHIP_SERVICE` variable, or all eligible services by default |
| `/preview api worker --duration=96h` | Create one four-day preview containing two services |
| `/preview all 24h` | Create a one-day preview with all eligible services |
| `/preview extend` | Add the organization default duration |
| `/preview extend 24h` | Add one day to the existing expiry without redeploying |
| `/preview destroy` | Remove the entire preview |

Repeat the original deploy command after publishing a new image to update the preview. Changing service membership requires deletion and recreation. Configure [GitHub and Slack](../../docs/cd-notifications.md) in SuparShip for deployment feedback. The workflow supplies the PR number. The GitHub integration uses a separate token.

## GitLab CI

Add the following entry to the root CI configuration, merging it into any existing include list.

```yaml
include:
  - local: /.gitlab/suparship-preview.yml
```

The Alpine job requires access to apk repositories to install Bash, curl and jq. Use an existing build stage in detached merge request pipelines. The optional preview jobs use `.post` and skip forks and merged-results pipelines. Only enable these jobs if same-project branch authors can be trusted with the token. Keep protected variables restricted to trusted pipelines.

## Gitea Actions

Use a Gitea version with manual workflow inputs and an `ubuntu-latest` runner with Bash, curl and jq. Run on the trusted default branch. Supply the PR number, operation and full image SHA. Omit the SHA for deletion. The workflow uses the number to name the preview and does not verify the PR head.

GitLab and Gitea use all eligible services and the default lease. They omit the GitHub-specific PR field. Use the SuparShip UI to extend their previews. Native GitLab and Gitea review comments are not supported.
