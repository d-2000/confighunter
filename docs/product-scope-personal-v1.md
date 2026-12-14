# Personal v1 product scope

**Status:** Approved product direction  
**Purpose:** Keep ConfigHunter small enough to finish and use as a personal tool.

## Product outcome

Install ConfigHunter on one VPS, manage it through its administrator panel, collect candidate configurations from sources and subscriptions, review and test selected candidates, compare the results, and copy a chosen configuration into the user's existing client.

ConfigHunter does not carry the user's traffic. It is not a relay, tunnel service, VPN, or replacement for an Xray/sing-box client.

## Included in v1

1. Add individual subscription URLs, individual configuration links, and public sources.
2. Collect, parse, normalize, deduplicate, and version supported configurations.
3. Store configuration payloads encrypted and protect the administrator panel.
4. Let the administrator review discovered configurations before testing.
5. Require explicit manual selection and confirmation before every benchmark batch.
6. Show results with clear test type, timestamp, and test location.
7. Rank candidates using available evidence. Until real proxy tests exist, label TCP reachability as TCP-only and do not present it as proof that a proxy works.
8. Show configuration details and provide a copyable full URI.
9. Keep a recoverable manual backup and restore path.

## Test locations

Test evidence from different locations must remain separate:

- **External VPS:** availability from the server's network.
- **User PC/network:** availability from the user's actual connection.

A result from the VPS must never be presented as if it were measured from the user's local connection. The user's PC test agent is a later v1 milestone, after the basic panel and safe test path are working.

## Safety boundary

- Unknown configuration payloads are untrusted data.
- Real Xray/sing-box execution must remain disabled until a disposable per-run sandbox and its network restrictions have been tested and accepted.
- No host-process fallback, privileged container, Docker socket inside the engine sandbox, or access from the sandbox to the database, keyring, worker, or control plane.
- Manual approval does not replace isolation or destination validation.
- TCP-connect checks and real proxy-protocol tests must be named and displayed as different test types.

## Explicitly deferred

- ConfigHunter acting as a traffic relay, tunnel, VPN, or proxy server.
- Egress Gateway as a user-facing product feature.
- pwbench or router integration.
- Public config publishing and public admin access.
- Multi-user accounts and role management.
- A feature-rich Telegram bot, elaborate reports, and nonessential dashboard modules.
- Automatic benchmark scheduling for newly discovered or stale configurations.

## Delivery order

1. Align documentation and defaults with this scope; remove contradictory claims without deleting useful underlying components.
2. Make the existing panel useful for source/config review, manual test approval, ranked results, and copying a URI.
3. Implement and verify real proxy testing in a disposable isolated runtime.
4. Add a separate test location on the user's actual PC/network.
5. Simplify installation and the day-to-day operating procedure.

A VPS deployment, public ingress change, runner activation, or destructive cleanup always requires separate explicit approval.
