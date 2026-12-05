# netbirdy Relay

The Relay carries overlay traffic when peers cannot establish a direct path.

TLS listeners use TLS 1.3 by default. Use `--min-tls-version` and
`--tls-profile`, or the generic environment mapping `NB_MIN_TLS_VERSION` and
`NB_TLS_PROFILE`. The strict profile accepts only SecP384r1MLKEM1024.

## Client certificate authentication

TLS listeners can verify client certificates with `--client-ca-file` (PEM CA
bundle), `--client-cert-mode` (`off`, `request`, or `require`, default
`off`), and `--client-crl-file` (optional revocation list). The CA bundle and
CRL reload when the files change. See docs/access-control.md for the rollout.
