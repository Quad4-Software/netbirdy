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
