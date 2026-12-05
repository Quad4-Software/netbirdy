# Relay and Signal access control

Relay and Signal can require every peer to prove its identity before it uses
the service. The mechanism is a token Management signs with its Ed25519 key.
The token is bound to the peer's WireGuard key and a second auth key, and every
connection proves possession of the auth key. A stolen token alone is not
enough to connect.

This replaces the legacy relay HMAC secret, which any peer can replay once it
leaks. Both services still accept legacy peers until you turn on required
mode, so existing deployments keep working during the rollout.

## Rollout order

Order matters. A peer can only present a bound token after Management signs
one, and Management only signs once it has a signing key.

1. Give Management a signing key.
2. Give every Relay and Signal the matching public key.
3. Wait until every peer has synced once and received its token.
4. Turn on required mode on Relay and Signal, and drop the legacy secret.

### Standalone management

Generate a PKCS#8 Ed25519 key and point `management.json` at it:

```sh
openssl genpkey -algorithm ed25519 -out /var/lib/netbird/peer_auth_signing.pem
```

```json
{
  "PeerAuth": {
    "SigningKeyFile": "/var/lib/netbird/peer_auth_signing.pem"
  }
}
```

Restart management. It logs the base64 public key at startup. Copy that key
for the next step.

### Standalone relay and signal

Pass the public key to every relay and signal server:

```sh
netbirdy-relay \
  --peer-auth-public-keys "<base64 key from management>" \
  --peer-auth-hostnames "relay.example.com" \
  --auth-secret "$OLD_SECRET"

netbirdy-signal run \
  --peer-auth-public-keys "<base64 key from management>" \
  --peer-auth-hostnames "signal.example.com"
```

`--peer-auth-hostnames` is optional but recommended. It binds proofs to the
names peers dial, so a proof captured on one relay cannot be replayed against
another. List the exposed address host of the server itself plus any global
name behind a load balancer. The list is exhaustive: the exposed host is not
added implicitly.

At this point both legacy and bound-token peers connect. Watch the logs for
`authenticated: true` and wait until all peers have synced.

### Flag day

On every relay and signal:

- add `--peer-auth-required`
- remove `--auth-secret` on relays

A relay refuses to start with both set, and refuses to start in required mode
without public keys. Peers without a bound token are now rejected before any
state is allocated for them.

Optionally add `--peer-auth-check-time` once every peer clock is in sync. It
refuses proofs signed more than ten minutes away from the server clock.

### Combined server

The combined server wires management, signal, and the local relay together.
One block in `config.yaml` covers all three:

```yaml
server:
  peerAuth:
    signingKeyFile: "/var/lib/netbird/peer_auth_signing.pem"
    hostnames: ["netbird.example.com"]
    required: false
    checkTime: false
```

Client certificate verification has its own block, applied to the local
relay and signal:

```yaml
server:
  clientCert:
    mode: "peer-auth"   # off, peer-auth, ca, or peer-auth-or-ca
    caFile: ""          # PEM bundle, for ca and peer-auth-or-ca
    crlFile: ""         # optional revocation list for CA-issued certs
```

`mode: peer-auth` is the recommended setting: it needs nothing beyond the
peer-auth keys you already configured. `ca` maps to the relay and signal
`require` mode for a bring-your-own-CA deployment.

The key is generated if the file is missing, and the local relay and signal
trust the derived public key automatically. Set `required: true` after every
peer has synced, and remove `server.authSecret` at the same time.

## Verify the rollout

- Relay logs show `authenticated: true` for peers with a bound token.
- A peer that never synced after step 1 falls behind on the flag day. Have it
  run `netbirdy down` and `netbirdy up` to force a fresh login and sync before
  you enable required mode.
- Signal refuses legacy registrations for a peer that is already connected
  with credentials, so a bound peer cannot be impersonated by a legacy one.

## Client certificates (mTLS)

Peer auth answers "is this a real peer of this network". Some deployments
also want the TLS layer itself gated, so even the handshake broker is only
reachable for machines your own PKI issued a certificate to. Signal, relay,
and the agent support mutual TLS for this. It is independent of peer auth:
you can run either or both. Everything defaults off.

### Server side

Signal and relay take the same three flags:

- `--client-ca-file` PEM bundle of the certificate authorities allowed to
  sign client certificates.
- `--client-cert-mode` one of `off`, `request`, `require`, `peer-auth`, or
  `peer-auth-or-ca` (default `off`). `request` verifies a certificate when
  one is presented and logs the result, which is useful for a dry run before
  enforcement. `require` refuses any connection without a valid certificate
  from your CA. The peer-auth modes need no CA at all and are described
  below.
- `--client-crl-file` optional PEM or DER certificate revocation list.
  Revoked certificates are refused. It applies to CA-issued certificates;
  peer-auth certificates need no CRL because they expire within a day.

The CA bundle and the CRL reload when the files change, so rotation and
revocation do not need a restart. If a file becomes unreadable after startup
the server keeps the last good copy and logs an error. Starting with
`require` and an unusable CA file fails rather than running unprotected.

Client certificates need the client authentication extended key usage, must
be valid at the time of the handshake, and must not use weak keys (RSA below
2048 bits, SHA-1 signatures). The hybrid post-quantum key exchange from the
TLS profiles keeps working with client certificates.

### Peer-auth certificates: mTLS without a CA

The peer-auth modes move the access gate into the TLS handshake itself using
the same Management-signed tokens as the application-layer proof. The agent
builds a short-lived self-signed certificate from its auth key, embeds the
token in it, and presents it automatically when the server asks for a
certificate. There is nothing to issue, distribute, or renew: no CA, no
signing RPC, no state on either side.

- `peer-auth` requires a valid peer-auth certificate. CA-issued certificates
  are not accepted.
- `peer-auth-or-ca` accepts either a valid peer-auth certificate or one
  signed by the CA bundle in `--client-ca-file`. Use it when servers or
  machines outside the peer fleet also need access.

## Combined server defaults

A combined server with no explicit configuration creates its peer auth
signing key under the management data directory on first start and runs the
local Relay and Signal in `peer-auth-optional` mode. New installs therefore
issue tokens and verify presented certificates without any flag. Upgrading
an existing install adds token issuance and optional verification only,
never a requirement: clients without a certificate connect exactly as
before, and explicit `clientCert.mode` or `peerAuth.signingKeyFile`
settings always win. When the counters show no `no_certificate` connections
left, enforce with mode `peer-auth` plus `peerAuth.required`.

- `peer-auth-optional` verifies and binds a peer-auth certificate when one
  is presented but accepts clients without one. It is the migration mode:
  run it while the fleet upgrades, watch who still connects without a
  certificate, then switch to `peer-auth` once every peer presents one. A
  presented but invalid certificate is always refused.

Both modes refuse to start without `--peer-auth-public-keys`, so a
misconfigured server fails closed instead of allowing everyone. The
recommended one-line hardening for a relay or signal is therefore:

```sh
--client-cert-mode peer-auth --peer-auth-required --peer-auth-public-keys "<base64 key>"
```

The first flag rejects strangers at the TLS handshake, the second keeps the
application-layer proof so a resumed or proxied connection is still
authenticated. When both layers are on, the proof also binds to the
certificate key, so a token extracted from memory cannot be replayed over a
different TLS connection.

Verification details: the certificate must be self-signed with the Ed25519
key it carries, chain length exactly one, valid now, with the client
authentication extended key usage. The embedded token must verify against
the configured Management keys, and the certificate public key must equal
the key the token binds. Anything else is refused. Session resumption is
re-verified, so a stolen session ticket does not bypass the check. The token
lives in a non-critical extension under the private enterprise arc
`1.3.6.1.4.1.99999.1.1` (a placeholder PEN, not registered; the extension
is only consumed by NetBirdy servers).

Revocation works by expiry, not by CRL: the certificate never outlives its
token, tokens expire quickly, and rotating a peer's keys or the Management
signing key invalidates everything derived from them. To cut off a peer,
delete or disable it in Management; its token stops being issued and the
old one expires.

### Agent side, automatic

An agent that has a peer-auth token presents a peer-auth certificate
whenever a server asks for one, with no configuration at all. A certificate
from `NB_CLIENT_CERT_FILE`/`NB_CLIENT_KEY_FILE` or the MDM keys takes
precedence when configured, for deployments that run their own CA. Legacy
agents without a token present no certificate, exactly as before: they keep
working against servers in `off`, `request`, or `peer-auth-or-ca` mode only
when the CA path accepts them, and are refused by `require` and `peer-auth`.

### Agent side

The agent presents a certificate only when the server asks for one. The
paths come from daemon-side configuration, never from CLI or RPC input,
because the daemon reads the files as root:

- environment variables `NB_CLIENT_CERT_FILE` and `NB_CLIENT_KEY_FILE`, or
- MDM keys `clientCertFile` and `clientCertKeyFile`, which win over the
  environment.

Both must be set together. The key file must be owned by root (or the daemon
user) and must not be readable by group or others; symlinks are refused. The
daemon re-reads the pair when the files change, so renewal does not need a
restart. `netbirdy status` shows the certificate subject and expiry when one
is configured, and the daemon logs a warning when it expires within 14 days.
