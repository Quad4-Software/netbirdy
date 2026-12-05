# Cryptography inventory

This inventory covers the primitives NetBirdy uses today and their post-quantum status. It reflects the code, not a target architecture.

| Area | Primitive in use | Post-quantum status |
| --- | --- | --- |
| Overlay transport | WireGuard NoiseIK with Curve25519, ChaCha20-Poly1305, BLAKE2s, and HKDF | Not post-quantum by itself. The built-in post-quantum exchange mixes an ML-KEM-1024 preshared key into the Noise handshake, hybrid by construction because the PSK combines with the X25519 output, and is opt-in through `--pq-psk auto` until mixed-version testing completes. Rosenpass can do the same for peers that use it. See docs/post-quantum.md. |
| Rosenpass | ML-KEM-style post-quantum key exchange from `go-rosenpass`, feeding a WireGuard preshared key | Provides post-quantum protection for peers when both sides initialize it. The CLI marks the feature deprecated because upstream NetBird has deprecated Rosenpass support. |
| Signal peer messages | NaCl box uses Curve25519, XSalsa20, and Poly1305 for encrypted signaling payloads | The end-to-end box is classical. In normal deployments the signal connection also uses TLS with hybrid key exchange. |
| Peer authentication | Ed25519 keys and signatures for management, signal, relay, and peer proof flows | Classical signatures. No ML-DSA support yet. |
| TLS server listeners | TLS 1.3 by default. Modern profile prefers X25519MLKEM768, then SecP384r1MLKEM1024, X25519, and P-384. Strict profile accepts only SecP384r1MLKEM1024. | Hybrid key exchange protects TLS sessions against store-now-decrypt-later attacks when the client supports the same group. |
| TLS certificates | ACME requests ECDSA P-256 certificates. The autocert fallback is RSA 2048. Static certificates are operator supplied. | Certificate signatures remain classical because public CA support for post-quantum certificates is not available. |
| Embedded SSH | `mlkem768x25519-sha256` first, then Curve25519 and selected ECDH key exchanges. Ed25519 and ECDSA host keys are preferred. RSA uses SHA-2 algorithms only. | Hybrid key exchange is supported when both peers use a recent Go SSH implementation. |
| OIDC and JWT | Algorithms come from the configured identity provider, commonly RS256 or ES256. PKCE uses SHA-256. | Depends on the identity provider. No post-quantum JWT validation is implemented. |
| Setup keys and PATs | Argon2id for stored secrets, with SHA-256 used for fingerprints and comparisons elsewhere in the control plane | Hashing is not the weak point in current quantum models. Grover's algorithm reduces brute-force cost but does not make SHA-256 or Argon2id obsolete. |
| Relay authentication | Time-limited HMAC-SHA256 tokens | Symmetric authentication. Practical post-quantum exposure is limited, but token secrecy still matters. |
| Update and repository signatures | Ed25519 signature chains | Classical signatures. There is no ML-DSA signing or verification path yet. |
| VNC remote access | Curve25519 key exchange inside the VNC authentication layer | Classical. The outer NetBirdy or TLS transport may add hybrid protection depending on configuration. |

## TLS profiles

Services that terminate their own TLS listeners accept two common flags:

- `--min-tls-version 1.3` or the matching environment variable. TLS 1.3 is the default. TLS 1.2 can be enabled only for compatibility and uses ECDHE AEAD cipher suites.
- `--tls-profile modern` or the matching environment variable. The modern profile is the default. It prefers hybrid post-quantum key exchange but keeps classical groups for compatibility.
- `--tls-profile strict` restricts the listener to TLS 1.3 and SecP384r1MLKEM1024. Clients without that group are refused.

The reverse proxy uses `NB_PROXY_MIN_TLS_VERSION` and `NB_PROXY_TLS_PROFILE`. Signal and Relay follow their existing generic environment mapping and use `NB_MIN_TLS_VERSION` and `NB_TLS_PROFILE`. Management uses `NB_MANAGEMENT_MIN_TLS_VERSION` and `NB_MANAGEMENT_TLS_PROFILE`.

Agent client connections keep Go's minimum TLS version so older TLS-terminating reverse proxies do not break upgrades. They still prefer hybrid key exchange groups, so a compatible terminator negotiates X25519MLKEM768.

## TLS client authentication

Relay and Signal can verify TLS client certificates in addition to the application-layer peer proof. Two independent mechanisms share the `--client-cert-mode` flag:

- Bring-your-own CA (`request` or `require`): certificates chain to an operator-supplied bundle in `--client-ca-file`, with optional revocation through `--client-crl-file`. Certificate signatures are classical, as with server certificates.
- Peer-auth certificates (`peer-auth`, `peer-auth-or-ca`): the agent mints a short-lived self-signed Ed25519 certificate carrying its Management-signed peer token in a private extension, and the server verifies the token against the Management public keys. No CA and no certificate issuance protocol are involved; revocation is by token expiry and key rotation rather than a CRL.

Both are transport gates on top of peer authentication, not replacements for it: peer identity still comes from the Management-signed token, and the hybrid key exchange of the TLS profiles applies to the session either way.

## Known gaps

- There are no ML-DSA signatures. Peer authentication, certificates, JWTs, and release signatures use classical public-key algorithms.
- Signal end-to-end encryption uses Curve25519 only. Hybrid TLS protects the transport, but a future signal protocol change is needed for end-to-end post-quantum encryption.
- Rosenpass is deprecated upstream and may be removed. The status output now reports whether Rosenpass has initialized a peer preshared key rather than treating feature negotiation as proof of protection.
- TLS 1.2 remains available as an explicit compatibility mode. It is not part of the strict profile.
