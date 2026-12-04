# Trusted Runner Broker lifecycle contract

Status: contract/preparation only. No runtime is selected or implemented.

## Scope

`internal/runner.BrokerExecutor` defines the trusted broker's narrow orchestration boundary around a future disposable-sandbox runtime. It is an implementation of the existing grant-aware executor interface, but it does not start processes, call Docker, configure networks, or enable isolated benchmarks.

The broker accepts only a validated `runner.Plan` and a short-lived grant token. It converts these into a closed `SandboxSpec` containing the engine identifier, generated config bytes, one pinned public IP/port, bounded resource limits, and the grant. There are no caller-controlled commands, arguments, image names, mounts, capabilities, devices, network attachments, DNS settings, or environment variables.

## Runtime interface

A future runtime must implement only:

- `Create(ctx, spec)`: create one fresh sandbox under a fixed, reviewed security profile. It must either be atomic or return a valid handle for every partially-created resource.
- `Wait(ctx, handle)`: wait for completion and return bounded exit metadata only. It must return promptly when the context is cancelled so the broker can terminate the full process tree. Raw engine stdout/stderr and config must not be returned.
- `Terminate(ctx, handle)`: stop the sandbox and every descendant.
- `Remove(ctx, handle)`: remove the sandbox and its resources.

The handle is an opaque bounded identifier returned by the runtime. It is never accepted from the worker or exposed through an API.

## Lifecycle and failure policy

The broker serializes runs. Its observable states are:

| State | Meaning |
| --- | --- |
| `ready` | No run is active; a new request may be considered |
| `running` | A single run owns the runtime; concurrent requests wait |
| `unhealthy` | Runtime cleanup cannot be trusted; all later requests are rejected |

For each accepted request:

1. Validate the plan and 32-byte bearer grant before contacting the runtime.
2. Create one sandbox with the typed, bounded specification.
3. Wait using the caller's context; timeout/cancellation is passed to the runtime.
4. On every path after a valid handle is returned, call both `Terminate` and `Remove` with a fresh bounded cleanup context.
5. Return only bounded result metadata. Never return raw runtime errors.

The broker permanently latches `unhealthy` when creation fails without a trustworthy handle, a returned handle is malformed, termination/removal fails, or an unexpected panic occurs. It does not attempt an automatic reset: an operator/runtime-specific recovery procedure must first prove that no orphaned sandbox remains. Both cleanup operations are attempted even if termination fails.

## Security boundary and non-goals

This contract does not prove that a runtime enforces network isolation, resource limits, image pinning, non-root execution, read-only filesystems, or process-tree cleanup. It does not implement config handoff, gateway connectivity, or a runtime health/recovery protocol. Those remain requirements in [ADR: Isolated benchmark sandbox trust boundary](architecture/adr-runner-sandbox-boundary.md).

In particular:

- Do not implement this interface by mounting a Docker socket into the broker or sandbox.
- Do not put an engine process on `runner_control`, `egress_control`, the default network, or the host network.
- Do not use production or Iran VPS hosts as a disposable adversarial test lab.
- Keep `DisabledExecutor` in the running command and keep both isolated benchmark feature flags false.
- A green unit/CI run validates the orchestration contract only; it is not runtime security certification.

A concrete runtime requires a separate design decision and adversarial tests on a disposable Linux host before any feature flag or deployment change.
