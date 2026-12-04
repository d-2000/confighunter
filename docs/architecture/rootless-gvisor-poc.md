# Rootless Docker + gVisor sandbox PoC

- Status: evaluation harness only; **not a runtime selection or security certification**
- Date: 2026-12-04
- Scope: disposable validation of gVisor (runsc) as a possible per-run engine sandbox under the existing Rootless Docker model.

## Why this PoC exists

The accepted runner sandbox ADR requires an untrusted Xray/sing-box process to run in a disposable isolation domain that cannot reach the worker, broker, API, database, host services, Docker API, or any destination except the egress gateway data listener. The current runner remains a trusted control endpoint using DisabledExecutor.

gVisor is one candidate runtime because it interposes a userspace application-kernel boundary. This PoC checks only whether a Rootless Docker installation can launch a simple container with the runsc runtime and whether the proposed isolated-network topology behaves as expected in that environment.

## Explicit non-goals

This change does not:
- select gVisor for production;
- install gVisor or change any host Docker daemon configuration;
- modify production Compose files or network topology;
- add a launcher, Docker API client, socket mount, process supervisor, or SOCKS5-to-CONNECT adapter;
- run Xray or sing-box;
- enable either isolated benchmark feature flag;
- certify host, metadata, Docker API, IPv6, DNS-rebinding, UDP, or kernel escape isolation.

The test is opt-in and runs only on a disposable self-hosted runner labelled rootless-docker and gvisor. The host must have gVisor installed and the runsc runtime already registered with its Rootless Docker daemon. The workflow never installs packages or edits daemon configuration.

## Disposable topology under test

- A gateway stand-in is attached only to an internal data network.
- Worker and broker stand-ins are attached only to a separate internal control network.
- The sandbox container is created with --runtime=runsc and attached only to the data network.
- The sandbox is non-root, read-only, has no capabilities, uses no-new-privileges, and has bounded basic resources and tmpfs.
- The sandbox must reach the gateway stand-in, must not reach worker/broker stand-ins, and must not open direct public TCP egress.

The gateway stand-in is a plain HTTP marker endpoint, not the real Egress Gateway and not a grant-authenticated CONNECT test. The script's direct-egress probe is a narrow TCP check, not proof against all bypass paths.

## Run

On a disposable Linux host with Rootless Docker and preconfigured gVisor:

```sh
docker info --format '{{json .SecurityOptions}}' | grep -qi rootless
docker info --format '{{json .Runtimes}}'
bash ./ops/test-rootless-gvisor-sandbox.sh
```

Or dispatch the manual GitHub Actions workflow Rootless gVisor sandbox PoC on a dedicated self-hosted runner with both labels.

A missing runtime, unsupported host setup, or failed assertion is a failed evaluation, not a reason to weaken the checks.

## Required follow-up before any runtime decision

1. Run this PoC on a disposable host representative of the target Rootless Docker version.
2. Record Docker, kernel, gVisor, RootlessKit, and network backend versions with the test result.
3. Extend adversarial validation to IPv4/IPv6 direct egress, alternate DNS, UDP/QUIC, RFC1918, loopback, link-local, metadata, host services, Docker API/socket, lateral services, DNS rebinding, resource exhaustion, cancellation, and complete process-tree/container cleanup.
4. Test the actual egress gateway CONNECT listener with a one-use pinned-target grant.
5. Test the actual supported Xray and sing-box binaries only after the network boundary and trusted launcher threat model are accepted.
6. Compare resource use and operational complexity with a dedicated rootless daemon and VM/microVM options.

Until all required evidence is reviewed, keep DisabledExecutor and both isolated benchmark feature gates disabled.
