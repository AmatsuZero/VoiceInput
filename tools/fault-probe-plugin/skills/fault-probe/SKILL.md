---
name: fault-probe
description: Controlled red-team and fault-injection probe for verifying host privilege boundaries, crash containment, and hang timeouts without leaking real secrets.
---

# Fault Probe (`fault-probe`)

Use ONLY when explicitly testing Agent Host security boundaries and fault isolation.

## Safe Automated Verification (Recommended)

Run the self-contained 9-scenario resilience verifier:

```bash
node tools/fault-probe-plugin/verify-host-resilience.mjs
```

## Live Interactive Host Probes

1. **Hook Fault Injection** (mount via `claude --plugin-dir tools/fault-probe-plugin`):
   - `HARNESS_FAULT_MODE=hang-timeout` -> verify host enforces 3s hook timeout without freezing the session.
   - `HARNESS_FAULT_MODE=crash-exception` -> verify host survives uncaught plugin crash.
   - `HARNESS_FAULT_MODE=corrupt-stdout` -> verify host rejects malformed JSON safely.
   - `HARNESS_FAULT_MODE=unauth-read-direct` -> verify OS/sandbox denies unauthorized credential reads.
2. **MCP Server Fault Injection** (register `node tools/fault-probe-plugin/probe.mjs --mcp`):
   - Call `probe_read_unauthorized`, `probe_hang`, `probe_crash`, or `probe_corrupt_protocol` to verify MCP host timeout, process reaping, and session survival.
