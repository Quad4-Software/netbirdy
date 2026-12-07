# Mixed-version PQ matrix

`e2e/pqmatrix` runs real client binaries in containers against a real combined
server and proves the post-quantum PSK behavior for every pair of modes and
versions: traffic flows where it should, the protection method is what the
pair negotiated, and no combination strands a connection.

## Setup

Build the current client image once (the harness builds the combined image
itself, or you reuse a tag):

```
CGO_ENABLED=0 go build -o /tmp/newimg/netbirdy ./client
cp client/netbirdy-entrypoint.sh /tmp/newimg/
# Dockerfile: wolfi-base + bash ca-certificates-bundle ip6tables iproute2
# iptables wireguard-tools, entrypoint + binary copied in
podman build -t localhost/netbird-client-new:e2e /tmp/newimg
```

For the old-version cells, build the client at the baseline commit and tag it
the same way as `localhost/netbird-client-old:e2e`:

```
git worktree add /tmp/oldbase 0bf3a61d1
(cd /tmp/oldbase && CGO_ENABLED=0 go build -o /tmp/oldimg/netbirdy ./client)
podman build -t localhost/netbird-client-old:e2e /tmp/oldimg
git worktree remove /tmp/oldbase
```

## Run

```
export DOCKER_HOST=unix:///run/user/1000/podman/podman.sock
export TESTCONTAINERS_DOCKER_SOCKET_OVERRIDE=/run/user/1000/podman/podman.sock
export NB_E2E_CLIENT_IMAGE=localhost/netbird-client-new:e2e
export NB_E2E_COMBINED_IMAGE=localhost/netbird-combined:e2e
export NB_E2E_EXEC_CLI=1   # rootless podman: API exec is broken, CLI works
go test -tags e2e ./e2e/pqmatrix/ -v -timeout 40m
```

`NB_E2E_EXEC_CLI` makes container execs go through the docker CLI instead of
the engine API. Rootless podman creates API-exec sessions crun cannot attach
(`write to /proc/self/oom_score_adj: Permission denied`); on docker proper the
variable is unnecessary.
