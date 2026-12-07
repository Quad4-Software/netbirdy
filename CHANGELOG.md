# Changelog

All notable changes to this project are documented here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/).

## 1.1.1 - 2026-12-07

### Added

- Built-in post-quantum preshared key exchange for the overlay tunnel. When
  both peers run this release, an ML-KEM-1024 shared secret is mixed into the
  WireGuard handshake as a preshared key, on top of the classical X25519
  key exchange, so the tunnel stays hybrid. `--pq-psk auto|off|require`
  controls the behavior, with `auto` the default. `netbirdy status` shows
  the protection method per peer, Management shows the mode each client
  reports, the desktop app has a settings toggle, and the `pqPskMode` MDM
  key manages it fleet-wide. Lowering the mode through the daemon API is a
  privileged operation. Peers that predate the exchange connect classically
  with one warning logged per peer. See
  [docs/post-quantum.md](docs/post-quantum.md).
- Client certificate authentication for Relay and Signal. The
  `--client-cert-mode` flag accepts `peer-auth` (certificates built from the
  Management-issued token, no CA needed), `ca`, `peer-auth-or-ca`, and
  `peer-auth-optional`, each combinable with `request` or `require`. The CA
  bundle and CRL reload when the files change, so rotation and revocation
  need no restart. Handshake metrics count outcomes per certificate result.
  The combined server creates a peer-auth signing key on first start and
  verifies certificates in optional mode by default. Standalone relay and
  signal switch to optional verification when verification keys are set.
  Agents present the certificate automatically. See
  [docs/access-control.md](docs/access-control.md).
- `--peer-cert-mode off|optional|required` on the Management gRPC listener,
  with the same token certificate verification. The token's WireGuard key
  must match the peer identity of peer RPCs.
- Shared TLS security profiles for the proxy, relay, signal, and management.
  TLS 1.3 is the default minimum version. The `modern` profile prefers the
  hybrid X25519MLKEM768 key exchange, the `strict` profile permits only
  SecP384r1MLKEM1024. `--tls-profile` and `--min-tls-version` flags and the
  matching environment variables are available per service. TLS 1.2 stays
  available as an opt-in through `--min-tls-version 1.2`. See
  [docs/cryptography.md](docs/cryptography.md).
- End-to-end harness for the post-quantum exchange under `e2e/pqmatrix` with
  setup notes in `tools/pqmatrix`. It runs real client and server binaries
  in containers across the mixed-version matrix.
- Fuzz targets for STUN parsing, domain normalization, peer-auth certificate
  verification, token parsing, the relay message codec, the upstream host
  normalizer, and the post-quantum wire messages.

### Changed

- Merged upstream NetBird main. Operator-visible changes include the client
  reconnecting to Signal after a long outage (grpc-go bump), DNS fallback
  upstreams refreshing on network changes, failover on EDE Prohibited
  responses, new MDM keys for network, SSH, force-relay, and desktop app
  settings, and removal of legacy network map code paths in Management.
- Rosenpass is deprecated. It still works and takes precedence when enabled,
  but the startup log now points at the built-in exchange, which needs no
  external service.
- Embedded SSH prefers the mlkem768x25519-sha256 hybrid key exchange and no
  longer offers SHA-1, CBC, arcfour, or weak MAC algorithms.
- The dashboard container's nginx now serves TLS 1.3 only. Browsers and
  tools that are limited to TLS 1.2 cannot connect anymore.
- The relay client send path reuses one transport buffer across packets.
- Relay connect latency, soak trends, and TLS handshake costs per profile are
  recorded in [docs/performance.md](docs/performance.md).

### Security

- Updated pion/dtls to the patched release, the go-tpm-tools chain to
  versions with the patched eventlog and attestation modules, cilium/ebpf
  and go-jose past reachable vulnerabilities, and forced glob to the patched
  release through the pnpm override.
- A peer-auth certificate presented to Relay or Signal is verified against
  the Management token keys, and every check fails closed.
- pion/stun v3.1.5 fixes a reachable vulnerability, but the upgrade pulls in
  pion/transport v4, which conflicts with the ICE layer in this release.
  The fix is deferred to a dedicated migration.

### Removed

- The proxy shield feature is gone, including the proxy engine, the
  management push API, the dashboard page, and the Wazuh shield inputs.
  Leftover shield entries in configuration files are ignored. There is no
  migration.

### Fixed

- Domain and hostname normalization rejects degenerate input found by
  fuzzing instead of accepting or mangling it.
- An environment-set post-quantum mode (`NB_PQ_PSK_MODE`) now reaches the
  daemon. Previously only the explicit flag was carried.
- The grpc library logger is installed before grpc is in use, fixing a data
  race in repeated in-process initialization.
- Management now notices a changed post-quantum mode in peer metadata.

### Upgrade notes

Upgrade the servers first, then the clients. Both directions are covered by
the mixed-version end-to-end matrix, so neither order strands peers, but
servers first is the tested rollout path.

After the upgrade, these defaults change behavior:

- Clients run the post-quantum exchange in `auto` mode. When both peers run
  this release the tunnel is hybrid. When one peer is older the connection
  falls back to classical WireGuard with one warning per peer in the log.
- The combined server verifies client certificates on Relay and Signal in
  optional mode, because it generates a peer-auth signing key on first
  start. Nothing is enforced: clients without a certificate connect exactly
  as before.
- Standalone relay and signal only verify certificates when verification
  keys are configured. Out of the box they behave as before.

Nothing in this release refuses a previously working client.

To opt out of the post-quantum exchange, set `--pq-psk off` on the client
or the `pqPskMode` MDM key to `off`. To plan the rollout, including pilot
groups and enforcement stages, follow the runbook in
[docs/post-quantum.md](docs/post-quantum.md). For the client certificate
modes see [docs/access-control.md](docs/access-control.md).

## 1.0.2

See the [GitHub release page](https://github.com/Quad4-Software/netbirdy/releases/tag/v1.0.2).
