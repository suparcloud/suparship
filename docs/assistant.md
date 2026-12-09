# AI assistant

The Assistant page is the second sidebar entry. Existing pages also have a floating
Assistant panel; opening it does not change the page layout or replace its controls.
The panel follows the current template, project, app, and selected app environment.
Opening the full page continues the same conversation. Conversations are held in
browser memory and cleared on logout/reload; they are not persisted to localStorage.

## Configure a provider

The assistant uses OpenAI's Responses API or Anthropic's Messages API. Configure
one or both on the **server**, choosing model IDs available to your account:

```sh
export SUPARSHIP_ASSISTANT_OPENAI_MODEL='<model-id>'
export SUPARSHIP_ASSISTANT_OPENAI_API_KEY='<api-key>'
# Optional second provider:
export SUPARSHIP_ASSISTANT_CLAUDE_MODEL='<model-id>'
export SUPARSHIP_ASSISTANT_CLAUDE_API_KEY='<api-key>'
```

A provider is enabled only when both its model and key are present. Users can
switch among configured providers in the composer. No keys are sent to the
browser. With neither provider configured, the page explains how to enable it.
Restart the server after changing provider configuration.

For Helm, create a Secret in the release namespace with `openai-api-key` and/or
`claude-api-key`, then set:

```yaml
assistant:
  existingSecret: suparship-assistant
  openaiModel: "<model-id>"
  claudeModel: "" # set to enable Claude; its secret key must also exist
```

Keep credentials out of Helm values and Git. The API server needs outbound HTTPS
access to `api.openai.com` and/or `api.anthropic.com`. Model capabilities must
include structured output (OpenAI) or forced tool use (Claude). There is no
automatic provider fallback: a failed request does not transmit the conversation
to another provider. OpenAI requests set `store: false`; provider account retention
policies still apply. The server does not log prompts, responses, or credentials.

## Supported workflows

- General guidance on platform setup, templates and apps.
- Contextual app discussions using authorized resource metadata and the selected
  environment; configuration values, secrets and credentials are not sent.
- Platform setup discussions using setup gate states, gated to organization admins.
- Template discussions using current fields and known value paths/types. Ask about
  usage to include accessible app/component chart references (bounded to 20 projects
  and 100 apps per project, with an explicit completeness flag). This is not a full
  deployment-impact analysis or an environment-specific version-pin inventory.
- Template developer-form proposals, previews in the existing form renderer, review,
  and explicit save by an organization administrator. Existing template controls
  continue working normally.

The model returns a complete proposed `developerValues` list. The server validates
field count, paths, types and the existing template constraints before exposing a
proposal, then revalidates before saving. New defaults cannot be introduced through
this path; existing defaults are preserved. Empty forms must be cleared through the
existing editor. Preview input edits are temporary and are not saved as app values.
Use follow-up messages to revise a proposal, then review that new proposal.

Saving uses the existing sync-safe template override mechanism and configuration
mirror. It updates only the form; it does not change Helm values or deploy apps.
The override is protected with Kubernetes resourceVersion, and a snapshot fingerprint
rejects stale proposals. Repeated saves of the same current field list succeed without
writing again. Chart-source changes are revalidated immediately before persistence;
there is no cross-resource transaction with an external chart synchronization.
Reload an already-open template editor after saving to see its updated fields;
unsaved editor drafts are never silently replaced.

App and platform configuration writes, chart imports, arbitrary shell commands,
secret entry and deployments remain in the normal UI. The assistant has no general
mutation or arbitrary HTTP tool. The initial implementation uses bounded synchronous
requests, not token streaming or background jobs.

## Access and limits

All endpoints require authentication. Context reads reuse existing HTTP handlers,
including their project and organization authorization checks. IDs supplied by the
browser are not trusted as authorization. Form saves independently require current
`org_admin` access; an AI proposal is not an authorization token.

Only metadata allowlists and template field structure are sent automatically. User
messages and field descriptions may themselves contain sensitive information, so
never paste credentials into chat. Resource metadata is treated as untrusted prompt
content, and responses are displayed as text rather than executable HTML.

Requests allow up to 30 messages / 48 KB of conversation, 60 KB of context and
4,096 output tokens. There is a 60-second provider timeout, cancellation, a per-user
single-flight limit, a two-second request interval, and at most eight concurrent
model requests per server process. These are workload guards, not organization
billing quotas. Audit events record actor, operation, resource, provider and outcome,
never conversation content. Apply deployment-wide rate limits if running many replicas.

## Validation

Provider tests use controlled HTTP transports for both APIs, including incomplete
responses, refusal and upstream errors. Server tests cover access control, redaction,
invalid proposals, stale edits and repeated saves. Browser tests use intercepted APIs
for the workspace, widget handoff, review gate, conflict and unconfigured states.
These checks require no paid API calls. Live integration requires operator-supplied
keys and a model configured as above.
