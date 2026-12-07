# Post-quantum tunnel protection

NetBirdy tunnels gain quantum resistance in two independent ways. The TLS
transport to Signal and Relay already negotiates hybrid key exchange
(X25519MLKEM768) where both ends support it. This document covers the second,
deeper layer: a post-quantum preshared key mixed into the WireGuard handshake
itself, so the tunnel stays confidential even against an attacker who records
traffic today and decrypts it with a future quantum computer.

## Threat model

The built-in exchange gives confidentiality against harvest-now-decrypt-later
attacks. It does not give post-quantum authentication. The Signal messages
that carry the exchange are authenticated by the existing NaCl box with the
peers' classical WireGuard static keys, so an attacker with a quantum computer
today could still impersonate a peer online. What they cannot do is decrypt
recorded tunnels later, because the ML-KEM shared secret was never visible on
the wire in a classically-breakable form.

## The hybrid argument

WireGuard's Noise handshake mixes the preshared key with its X25519
Diffie-Hellman output. The key exchange behind the PSK is ML-KEM-1024, the
CNSA 2.0 parameter set. The result is hybrid by construction: an attacker must
break both ML-KEM and X25519 to recover the session, and either one alone
protects the tunnel if the other falls.

## The exchange

1. The offerer generates an ephemeral ML-KEM-1024 key pair and puts the
   encapsulation key in its offer, inside the end-to-end encrypted Signal
   body. The decapsulation key never leaves memory.
2. The answerer encapsulates against it and returns the ciphertext plus a key
   confirmation tag in its answer.
3. Both sides derive the PSK with HKDF-SHA-512:
   input key material is the shared secret concatenated with the operator
   configured classical preshared key when one exists, the salt is the two
   WireGuard public keys in sorted order, and the info string binds the
   protocol version, the ICE session id, and the SHA-512 transcript of the
   encapsulation key and ciphertext.
4. The confirmation tag is HMAC-SHA-256 over the transcript keyed by the
   derived PSK. ML-KEM uses implicit rejection, so a tampered ciphertext does
   not produce an error, it produces a different key. The tag is what detects
   the mismatch before either side programs the key, and before the WireGuard
   handshake would silently die.

A full exchange costs about 375 microseconds once per connection setup, so it
is negligible next to the ICE handshake it rides on. A fresh key pair is
generated for every exchange, and the decapsulation key and shared secret are
zeroized after use.

Glare, both peers offering at once, resolves deterministically: the exchange
initiated by the peer with the lexicographically smaller WireGuard public key
wins on both sides, and the loser discards its pending decapsulation key.
Because the session id is part of the transcript, a ciphertext replayed from
another connection attempt never passes the confirmation check.

## Modes

`--pq-psk auto|off|require`, default auto.

The mixed-version runtime matrix (`e2e/pqmatrix`) proves every pairing with
real binaries in containers: auto against auto completes the exchange and
carries traffic with ML-KEM-1024 protection, auto against off and against
clients that predate the exchange falls back to classical without stranding,
require refuses non-supporting peers cleanly instead of hanging, and old
clients interoperate with the new servers unchanged, and new clients against
the pre-upgrade servers complete the exchange and carry traffic just the
same, so neither upgrade order strands anyone. Killing one peer of an
established pair mid-session and rebooting it restores the tunnel within
seconds, with both sides re-running the exchange and passing traffic again.

- auto uses the exchange when both sides support it. A peer that never
  advertises support connects classically, with one warning logged per peer.
  Once a peer has advertised support there is no downgrade: if the exchange
  fails or times out, the connection retries the exchange with backoff rather
  than falling back, because a network attacker could otherwise drop packets
  to strip the protection.
- require refuses to configure a peer that cannot complete the exchange.
- off disables the mechanism entirely.

Lowering the mode over the daemon IPC is a privileged operation, like other
security-weakening changes.

## Rosenpass

Rosenpass is deprecated in favor of the built-in mechanism. It remains in the
tree and keeps working for anyone who enabled it, and nothing about its
behavior changes. When both are available for a peer, Rosenpass owns the
preshared key exactly as it does today and the built-in exchange does not run
for that peer, never both. The deprecation plan: the built-in mechanism is
the preferred path once it is enabled by default; Rosenpass removal is not
scheduled before a later release once fleet telemetry shows built-in
coverage.

## Implementation status

The exchange is wired end to end: the core lives in `client/internal/pqpsk`
with unit and fuzz coverage, the material rides in the encrypted Signal body
as an optional field old clients ignore, and the connection state machine in
`client/internal/peer` drives offers, answers, glare resolution, retries,
and the endpoint gate. `--pq-psk` and `NB_PQ_PSK_MODE` select the mode, the
MDM key `pqPskMode` enforces it, and lowering it over the daemon IPC is a
privileged operation.

One deliberate deviation from the original design: when Rosenpass is enabled
locally the built-in exchange does not run for any peer, even one without
Rosenpass support. The mixed case is a misconfiguration Rosenpass strict
mode already refuses and permissive mode already falls back from, and
running both key-establishment systems on one connection invited exactly the
inconsistency the design forbids. Rosenpass behavior is unchanged in every
configuration.

The per-peer protection method shows in `netbirdy status` (detailed and
json/yaml), the desktop settings expose the mode selector, the MDM document
templates carry `pqPskMode` on every platform, and peers report their
configured mode to management, where the peers API exposes it as
`pq_psk_mode`. The mixed-version runtime matrix lives in `e2e/pqmatrix` and
its results are recorded below.

## Fleet visibility and rollout

Every client reports its configured mode in the login and sync system meta,
and the peers API exposes it as `pq_psk_mode` on each peer's local flags,
absent for clients older than the field. Counting coverage is a query over
the peer list, for example:

```
curl -H "Authorization: Token <pat>" https://<management>/api/peers \
  | jq '[.[] .local_flags.pq_psk_mode // "unreported"] | group_by(.) | map({mode: .[0], count: length})'
```

`unreported` means a client older than the field: treat it as a client
without the exchange. Coverage is complete when no peer reports
`unreported` or `off`.

### Rollout stages

1. Upgrade the servers first. The combined server provisions the peer-auth
   signing key and defaults relay and signal to `peer-auth-optional`, which
   accepts every existing client unchanged while counting handshakes by
   certificate result (`certificate_valid`, `certificate_invalid`,
   `no_certificate` on the relay and signal metrics endpoints). Watch the
   counters: they tell you how many clients present peer-auth material
   before you enforce anything.
2. Upgrade the clients. Nothing changes behaviorally until the mode is
   raised, because the default remains inert per-version as documented
   above.
3. Verify coverage through `netbirdy status` on a pilot peer (the per-peer
   `Post-quantum protection` method) and the `pq_psk_mode` fleet query.
4. Enforce `require` on a pilot group through MDM (`pqPskMode`) or the
   `--pq-psk` flag, watch for refusal log lines, and roll out wider once the
   pilot is clean.
5. Only then enforce the server side: relay and signal with
   `--client-cert-mode peer-auth --peer-auth-required`, and management with
   `--peer-cert-mode required` where management terminates TLS itself.
   Behind a TLS-terminating reverse proxy the certificate never reaches
   management, so required there refuses every peer; keep optional in that
   topology.

Rollback at every stage is the inverse step: lower the client mode (a
privileged change on the daemon IPC), or relax the server mode back to
optional. No stage is one-way.

### Migrating off Rosenpass

A peer with Rosenpass enabled keeps using it: Rosenpass owns the preshared
key for every one of its peers and the built-in exchange does not run, so a
mixed Rosenpass and built-in fleet never double-keys a connection. To
migrate, disable Rosenpass and set `--pq-psk auto` (or the `pqPskMode` MDM
key) in the same configuration push. Tunnels re-establish with the built-in
protection where both sides support it. Peers still on Rosenpass and peers
already migrated interoperate classically until the last Rosenpass peer is
migrated, exactly as a Rosenpass peer and a non-Rosenpass peer always have.
The startup warning Rosenpass prints is informational and safe to ignore
during the migration window.
