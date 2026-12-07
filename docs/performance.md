# Performance notes

Measured facts about the hot paths, plus how to reproduce every number.
Everything here was measured on the development host; treat absolute numbers
as machine-specific and look at the shape, not the digits.

## Per-packet allocation state

The forwarding hot paths are already allocation-free in the common case.
Measured with `go test -run '^$' -bench X -benchmem`:

```text
client/firewall/uspfilter BenchmarkInbound_NormalPacket     0 B/op  0 allocs/op
client/firewall/uspfilter fragment paths                    0 B/op  0 allocs/op
client/iface/bind BenchmarkWriteTo_DualStack_IPv4Only       0 B/op  0 allocs/op
client/iface/bind BenchmarkWriteTo_DirectUDPConn            0 B/op  0 allocs/op
```

The one exception found and fixed in this audit was the relay client send
path, which allocated a fresh transport message per packet:

```text
BenchmarkWriteTo before   1587 ns/op   1280 B/op   1 allocs/op
BenchmarkWriteTo after      72 ns/op      0 B/op   0 allocs/op
```

Reproduce:

```sh
go test -run '^$' -bench BenchmarkWriteTo -benchmem -count 10 ./shared/relay/client/
```

The fix pools the marshal buffer. It is safe because every dialer transport
is synchronous for the caller: the websocket writer flushes each frame before
Write returns, and quic-go copies datagram payloads inside SendDatagram.

## Encryption and proxy entry costs

Per-connection and per-message costs that are not per-packet but worth
knowing:

```text
encryption BenchmarkEncryptDecryptUncached   ~770 us/op   18 allocs/op (key setup dominates)
encryption BenchmarkEncryptDecryptCached     ~12 us/op    3 allocs/op  1112 B/op
proxy/internal/tcp BenchmarkPeekClientHello_TLS     ~3-5 us/op  9 allocs/op (once per connection)
proxy/internal/tcp BenchmarkPeekClientHello_NonTLS  ~0.9 us/op  7 allocs/op
```

The cached encryption path still allocates about 1 KiB per message. It is a
control-plane cost (signal messages), not a data-plane one, so it was left
as is.

## Tunnel transport audit

Userspace-mode receive already uses UDP generic receive offload: the ICE
bind reads coalesced messages and splits them with the wireguard-go backend
(`SplitCoalescedMessages`/`GetGSOSize` in `client/iface/bind/ice_bind.go`).
`DefaultMTU` is 1280, which is conservative enough to cover relay and ICE
encapsulation overhead without fragmentation on most paths.

No throughput numbers are claimed here: measuring real tunnel throughput
requires either rootful networking on a sacrificial host or the privileged
container harness, and this audit did not produce a trustworthy end-to-end
number. What exists is microbenchmarks of the components above.

## Leak and soak coverage

`TestClientConnectCyclesDoNotLeakGoroutines` in `shared/relay/client` runs
200 connect/close cycles against a real in-process relay server; the
goroutine count is flat (6 before, 6 after). The soak variant runs 10000
cycles and is gated behind an environment variable because it takes minutes:

```sh
NB_SOAK=1 go test -run TestSoakConnectCycles ./shared/relay/client/ -v
```

Last run: goroutines 6 to 6, heap in use 4.6 MiB at the start of the cycle
loop and 3.4 MiB after settle. No growth in either signal.

## Reproducing everything

```sh
go test -run '^$' -bench . -benchmem -count 10 ./client/firewall/uspfilter/
go test -run '^$' -bench . -benchmem -count 10 ./client/iface/bind/
go test -run '^$' -bench . -benchmem -count 10 ./proxy/internal/tcp/
go test -run '^$' -bench . -benchmem -count 10 ./encryption/
go test -run '^$' -bench BenchmarkWriteTo -benchmem -count 10 ./shared/relay/client/
```

Compare before and after a change with benchstat (`go install
golang.org/x/perf/cmd/benchstat@latest`) and keep only diffs with p < 0.05.

## Post-quantum PSK exchange cost

`BenchmarkExchange` in `client/internal/pqpsk` measures the full built-in
ML-KEM-1024 exchange: encapsulation key generation, encapsulation,
decapsulation, and the HKDF-SHA-512 pre-shared key derivation. On an AMD
Ryzen-class machine one exchange costs about 375 microseconds and 35 KiB
in 71 allocations. The exchange runs once per peer connection setup, so it
is invisible next to the ICE and signaling round trips around it.

Re-run with:

```sh
go test ./client/internal/pqpsk/ -run xxx -bench . -benchtime 100x
```

## Relay connect latency and soak

`TestSoakConcurrentConnects` and `TestSoakConnectCycles` in
`shared/relay/client` are gated behind NB_SOAK=1 and measure a real
in-process relay server. On the shared test machine, run at a deliberately
modest level (hundreds of clients, not the thousands a dedicated host
sustains):

- 200 concurrent clients connect with zero failures in 95 ms wall time,
  p50 connect latency 60 ms, p99 94 ms.
- Holding 200 connections idle for 30 seconds costs about 8 goroutines and
  91 KiB of heap per connection.
- 10000 connect/disconnect cycles leave goroutines flat at baseline and
  heap in use no higher than at the start, so neither the client nor the
  server leaks across churn.

Re-run with:

```sh
NB_SOAK=1 go test -run TestSoak ./shared/relay/client/ -v
```

## TLS handshake cost by profile

`BenchmarkHandshake` in `util/tlspolicy` measures one loopback TLS 1.3
handshake per profile. On the shared test machine: modern costs about
0.74 ms per handshake (roughly 1350 handshakes per second per core),
strict about 1.95 ms (roughly 510), because the strict profile pins the
CNSA 2.0 hybrid key exchange while modern can negotiate a lighter group.
The handshake happens once per connection, so even strict stays invisible
next to the traffic the connection then carries.

Re-run with:

```sh
go test ./util/tlspolicy/ -run xxx -bench BenchmarkHandshake -benchtime 300x
```
