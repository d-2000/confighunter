# Product decision: manual benchmark approval and remote access controls

**Decision date:** 2026-12-13  
**Status:** Approved product requirements; implementation pending.

This document records the owner's decisions for ConfigHunter. It supersedes any earlier product assumption that newly discovered configurations may be benchmarked automatically or that public admin access must remain permanently disabled.

## 1. Automatic discovery, manual benchmark approval

### Required behavior

1. ConfigHunter may automatically discover and collect candidate configurations from enabled Telegram sources, websites, GitHub, and other configured public sources.
2. Collection, parsing, normalization, fingerprinting, duplicate detection, metadata extraction, and storage may run without per-config approval.
3. Newly discovered configurations must be visible in the admin console before any connection test is started.
4. No discovered configuration may be submitted for a connection benchmark automatically by the scheduler, collector, worker, or probe.
5. The administrator chooses which configurations to test:
   - select individual rows;
   - select multiple rows;
   - use **Select all** for the current result set (with the selected count clearly shown);
   - review a confirmation summary and explicitly confirm **Test selected**.
6. Only the confirmed selection may be queued. The server must validate the selection, record the administrator action in the audit log, and prevent duplicate active benchmark jobs.
7. Configurations not selected remain stored and available for later review. Rejecting or leaving a config unselected must not delete it.
8. The UI must clearly distinguish discovery status from test status, for example: newly discovered / awaiting review / selected and queued / running / completed / failed. A TCP-connect result must not be presented as proof that a proxy protocol works.

### Safety boundary

- Untrusted config payloads remain data and must never be executed by the server process.
- Real Xray or sing-box execution is allowed only through the dedicated isolated Runner and Egress Gateway after the sandbox and egress-isolation acceptance checks pass.
- Manual approval is required before every batch of connection tests. Approval does not waive sandboxing, destination validation, resource limits, cleanup, or audit requirements.
- Until the isolated runtime is proven, the UI may offer only the currently supported safe TCP checks; it must not imply that real proxy-protocol testing is available.

### Scheduler change

The existing scheduler may continue to discover/fetch enabled sources, parse and store candidates, recalculate scores from existing observations, and perform housekeeping. It must no longer enqueue benchmark jobs for newly discovered, untested, or stale configurations. Benchmark queue creation must originate from an authenticated, explicit administrator action.

## 2. Daily Telegram discovery report

Provide settings for:

- daily report enabled/disabled;
- delivery time, editable by the administrator;
- explicit timezone selection (default may be the configured project timezone);
- report counts for newly discovered unique configs and, where available, sources checked and duplicates detected.

The report must cover a clearly defined reporting window, use idempotent scheduling so a restart does not send duplicate reports for the same local date, and record delivery success/failure for troubleshooting. Telegram credentials remain secret and are never shown in the UI or logs.

## 3. Manually controlled public admin access

Provide a setting that lets the administrator enable or disable public network access to the admin console/API.

### Required behavior

- **Disabled:** the application remains reachable through loopback/local access and an administrator-managed SSH tunnel; public ingress to the admin service is closed.
- **Enabled:** the administrator can reach the authenticated admin console/API from outside the home/shop network, including directly via the VPS public IP.
- The switch must control the actual ingress/firewall or reverse-proxy boundary. A UI-only flag is insufficient.
- Public access requires HTTPS, password plus TOTP authentication, CSRF/origin protections, rate limiting, and no direct exposure of PostgreSQL, Runner, or Egress Gateway.
- The UI must show the current effective access state, not merely the requested setting.
- When public access is disabled, remotely re-enabling it cannot depend on the disabled public route; re-enablement must remain possible through loopback or SSH administration.
- Changes must be audited. A failed ingress update must leave the service in the safer closed state and report that the requested change was not applied.

The VPS must not be made public until the complete ingress path, TLS certificate for the chosen IP/hostname, firewall behavior, and recovery path have been verified. This requirement does not authorize an immediate production exposure.

## 4. Xray and sing-box runtime

Xray and sing-box are required engine options for real proxy-protocol benchmarks. They must run in the dedicated Runner, not inside the API Server or general-purpose Worker.

Implementation requires:

- pinned and reproducible engine versions;
- per-run disposable isolation and strict CPU, memory, process, file, and time limits;
- egress only through the trusted Egress Gateway with destination pinning and no bypass path;
- no host networking, Docker socket, cloud metadata, private/link-local network, alternate DNS, or uncontrolled IPv6/UDP path;
- bounded config/result handoff, redacted logs, and complete process/network/resource cleanup;
- fail-closed behavior for unsupported protocols/options or any isolation uncertainty;
- adversarial tests demonstrating the isolation properties before real engine execution is enabled.

Installing the binaries alone is not sufficient and must not trigger enabling the Runner.

## 5. Acceptance checklist

- [ ] Discovery and collection continue automatically for enabled sources.
- [ ] No scheduler/worker/probe path can enqueue a config benchmark without an audited admin approval.
- [ ] Config list supports individual selection, multi-selection, Select all, selected count, and explicit confirmation.
- [ ] Unselected configs remain stored and untested.
- [ ] Daily Telegram report can be enabled/disabled and its local delivery time/timezone changed in Settings.
- [ ] Daily report is idempotent per local calendar date and reports unique newly discovered configs.
- [ ] Public access setting controls real ingress and accurately reports effective state.
- [ ] Public access can be disabled, and can be re-enabled through a safe local/SSH recovery path.
- [ ] Public IP access works only with HTTPS and the full admin authentication/security controls.
- [ ] Xray and sing-box run only inside the isolated Runner; sandbox and egress adversarial tests pass before enabling real execution.
- [ ] No production VPS exposure or Runner activation occurs without a separate explicit deployment approval.

## 6. Scope and sequencing

These requirements update the product direction. They do not mean the features are already implemented.

Recommended implementation order:

1. Remove automatic benchmark enqueueing and add explicit selection/approval workflow.
2. Add daily discovery reporting and its Settings controls.
3. Implement effective public-ingress control and the SSH/local recovery path.
4. Complete isolated Xray/sing-box Runner and Egress Gateway validation.
5. Conduct a controlled production rollout only after separate approval.

Existing manual encrypted backup and recovery requirements remain in force. This decision does not expand the current Internal Alpha backup scope or authorize automatic backups, retention, or pwbench integration.
