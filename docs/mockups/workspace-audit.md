# Project and service UI audit

Reference: [interactive demo](projects-services.html) and [feature coverage](feature-parity.md).

| Surface | Expected behavior during migration |
| --- | --- |
| Projects and project settings | Keep users on project routes. Identify shared source settings explicitly before opening Classic. |
| Service inventory and template handoff | Open the service manager directly. Closing and resuming it keeps the draft without showing the Classic component inventory. |
| Service configuration | Keep the service identity in the header. Check environment and cluster scope, highlighted overrides, developer form, YAML, effective values and review together. |
| Deployments, reviews and approvals | Keep project and service context when following review links. Preserve the source deployment scope. |
| Previews | Resolve both source project and app before linking. Leave unmapped names as text. Use source identifiers for deletion. |
| Templates, organization and integrations | Use workspace labels while preserving literal template tokens, chart descriptions and API fields. |
| Assistant | Route mapped drafts to the workspace. Label Classic handoffs explicitly when a native target is unavailable. |
| Classic | Verify the switch, direct app URLs, component editing and deployment history independently. |

## Verification

Run `node docs/mockups/check-journeys.cjs` from the repository root for the reference demo. Run `npm run build` and `CI=true npx playwright test --workers=4` from `ui` for the application.

The local Kind pass covered 28 route and tab visits. Focused checks included Shipnotes service manager close and resume, five preview links, the staging east cluster override, a bootstrap-probe replica draft through GitOps review, and Classic Shipnotes deployment history. Live checks stopped before publishing. The route audit checks navigation and visible content and does not establish pixel-level parity.
