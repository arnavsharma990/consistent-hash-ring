# Security policy

## Supported versions

Security fixes land on the latest release line only.

| Version | Supported |
| --- | --- |
| 0.3.x | ✅ |
| < 0.3 | ❌ |

## Reporting a vulnerability

Please **do not** open a public issue for security problems.

Use GitHub's private reporting: go to the repository's **Security** tab and
choose **Report a vulnerability**, or use
<https://github.com/arnavsharma990/consistent-hash-ring/security/advisories/new>.

Include:

- a description of the issue and its impact,
- steps or a minimal program to reproduce it,
- affected version/commit and your Go version and OS.

You can expect an acknowledgement within a few days and a fix or mitigation
plan for confirmed issues. Credit is given in the changelog unless you prefer
to stay anonymous.

## Scope

RingMesh runs as an HTTP service and a Go library. Areas of interest:

- input handling in the HTTP API (malformed JSON, oversized bodies, path
  parameters),
- concurrency bugs (races, deadlocks) in the ring, cluster or cache,
- denial-of-service through unbounded work,
- data mishandling in snapshots (import/export).

Out of scope: deployments that expose `ringd` to the public internet without
authentication (it is a development/demo service), and issues in
dependencies (there are none outside the Go standard library).
