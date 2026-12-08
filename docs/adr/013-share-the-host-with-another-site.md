# 013 — Share the live host with another site

**Status:** Accepted · 2026-12-09.

## Context

The owner's AWS credits ran out on 2026-12-07. The account ran two `t4g.small`
instances: this one, and one in `ap-southeast-1` for the owner's AU-Van demo.
AWS's t4g free trial covers 750 instance hours a month, which is one
instance, so the second was billed: $25.73 for both in November, against
about $5.60 for one host's disk and address. Both stacks fit in this host's
memory with room to spare.

## Decision

AU-Van runs on this host beside VetMiMi. This Caddy owns ports 80 and 443 and
serves any `deploy/compose/caddy/sites/*.caddy` file on the server; those files
are gitignored server state. It reaches the other site's own proxy over a
Docker network, `shared-edge`, that only Caddy joins here, so the other
project's `web` and `api` containers can never answer for VetMiMi's names.

## Consequences

- One instance is a single point of failure for both sites, as it already was
  for VetMiMi alone.
- AU-Van's deploys build on this host. Its containers have memory limits, and
  its deploy prunes its build cache, so it cannot fill the disk or starve
  VetMiMi's containers, which keep their own limits.
- A broken file in `sites/` stops a Caddy reload, and every release reloads
  Caddy; Caddy keeps its running configuration, but validate after editing
  one (`deploy/README.md`, "Other sites on this host").
- Nothing changes for VetMiMi's own domains, certificates or video sessions.
