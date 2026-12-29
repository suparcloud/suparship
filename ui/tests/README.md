# App-details browser regression

Run from `ui/`:

```sh
npm ci
npx playwright install chromium
npm run test:browser
```

The test starts Vite on localhost:5188 and mounts the real app-details page with an eight-component, three-environment fixture. API responses are intercepted; it never contacts a cluster or secret backend. It covers live-refresh draft retention, closing/reopening drawers, environment switching, page switching, search, secret reveal hiding, preserved component-management controls, selective configuration writes, stale-target detection, and mobile drawer bounds. Failure traces and screenshots go to `test-results/`.

Backend authorization and configured-backend failure behavior are tested separately:

```sh
go test ./internal/server ./internal/secrets ./cmd/suparship
```
