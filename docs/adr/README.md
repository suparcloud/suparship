# Architecture Decision Records

This directory contains Architecture Decision Records (ADRs) for suparship.

ADRs document significant decisions that shaped the system's design, API surface, and UX model. They are meant to be concise, implementation-oriented, and written at the time the decision is made.

## Index

| ADR | Title | Status |
|-----|-------|--------|
| [ADR-0001](0001-app-as-primary-deployment-object.md) | App as Primary User-Facing Deployment Object | Accepted |
| [ADR-0002](0002-app-vs-stack-boundary.md) | App ↔ Stack Boundary & Deployment Variants | Accepted |
| [ADR-0003](0003-source-qualified-template-identity.md) | Source-qualified template identity (`<source>.<chart>`) | Accepted |
| [ADR-0004](0004-release-pipeline-and-integration-reservations.md) | Separate release delivery from integration reservations | Superseded by ADR-0005 |
| [ADR-0005](0005-verified-release-promotion.md) | Promote verified releases independently of staging pins | Accepted for implementation |

| [ADR-0006](0006-optional-persistent-release-validation.md) | Optional persistent release validation | Accepted |

| [ADR-0007](0007-ephemeral-release-validation.md) | Optional ephemeral release validation workloads | Accepted |

| [ADR-0008](0008-shared-read-projections.md) | Shared background UI read projections | Accepted |

| [ADR-0009](0009-optional-app-change-reviews.md) | Optional app/environment change reviews | Proposed |

## Related docs

- [docs/templates.md](../templates.md) — Template authoring guide: app-first model, component topology, environment overrides, secrets.

## Format

Each ADR follows the structure:

- **Status** — `Proposed` / `Accepted` / `Superseded by ADR-XXXX`
- **Context** — What situation or tension motivated the decision
- **Decision** — What was decided
- **Consequences** — Impact on subsystems and developer/user experience
- **Migration strategy** — How existing code and behaviour transitions

| [ADR-0010](0010-independent-services.md) | Team, Project and independently deployed Services | Accepted for 0.2 |
## Contributing

When a decision meaningfully changes the product model, API shape, UX hierarchy, or GitOps layout, add a new ADR rather than editing an existing one. Reference the superseded ADR and update the table above.
