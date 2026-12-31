# Cloud regression tests

From `cloud/`, with Node.js 22.15+ (or a newer supported Node.js release):

```sh
npm install --package-lock=false
npm test
```

These tests call the real Worker HTTP handler using `.test` URLs. No service is
started, no credentials are needed, and no production endpoints are contacted.
The production D1 schema and SQL run against a fresh in-memory `node:sqlite`
database per test. The adapter implements only the D1 methods used here.

The `cloudflare:workers` base class is replaced to let Node import the handler.
R2 conditional writes, rate-limit bindings, assets, and Durable Object RPCs are
test doubles. The tests exercise:

- Project creation, owner authorization, viewer read-only access and revocation.
- Storage paths, size limits, project/global quotas, reservation cleanup,
  immutable writes, and manifest ETag compare-and-swap.
- Separate recording allocation (25 MiB/project, 500 MiB shared), automatic
  migration of existing recording charges, expiry/deletion, failed writes, and
  preservation of the owner's full 250 MiB code-upload quota. Code and recordings
  still share the existing 9,000 MiB physical hosted-storage ceiling.
- Browser-chat registration, redirect validation, pairing, PKCE code exchange,
  refresh rotation, expiry, and MCP access.
- Legacy and envelope crash ingestion, DSN checks, body limits, rate limits,
  CORS, and dispatch to crash/live RPCs.

This is handler-level regression coverage, not a Cloudflare integration suite.
It does not verify real D1/R2 concurrency, deployed bindings, Durable Object
persistence/alarms/WebSockets, browser UI flows, or an external OAuth client.
Sentry scrubbing has separate test ownership.
