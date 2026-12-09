import { describe, expect, it } from "vitest";
import type { Peer } from "@/interfaces/Peer";
import {
  classifyPeerPQProtection,
  countPeersSummary,
  peerPQProtectionFilterValue,
  peerShowsClassicalPQLabel,
  peerShowsPQProtectionBadge,
} from "@/modules/peer/pqProtection";

function peerWithFlags(
  local_flags: Peer["local_flags"],
  overrides: Partial<Peer> = {},
): Peer {
  return {
    name: "test",
    ip: "100.64.0.1",
    connected: true,
    last_seen: new Date(),
    os: "linux",
    version: "1.0.0",
    ssh_enabled: false,
    hostname: "test",
    dns_label: "test.netbird.cloud",
    last_login: new Date(),
    login_expired: false,
    login_expiration_enabled: false,
    inactivity_expiration_enabled: false,
    approval_required: false,
    city_name: "",
    country_code: "",
    connection_ip: "",
    serial_number: "",
    ephemeral: false,
    local_flags,
    ...overrides,
  };
}

describe("classifyPeerPQProtection", () => {
  it("returns rosenpass when Rosenpass is enabled", () => {
    expect(
      classifyPeerPQProtection(
        peerWithFlags({
          rosenpass_enabled: true,
          rosenpass_permissive: false,
          pq_psk_mode: "require",
        } as Peer["local_flags"]),
      ),
    ).toBe("rosenpass");
  });

  it("returns require for pq_psk_mode require", () => {
    expect(
      classifyPeerPQProtection(
        peerWithFlags({
          rosenpass_enabled: false,
          pq_psk_mode: "require",
        } as Peer["local_flags"]),
      ),
    ).toBe("require");
  });

  it("returns auto for pq_psk_mode auto", () => {
    expect(
      classifyPeerPQProtection(
        peerWithFlags({
          rosenpass_enabled: false,
          pq_psk_mode: "auto",
        } as Peer["local_flags"]),
      ),
    ).toBe("auto");
  });

  it("returns classical for pq_psk_mode off", () => {
    expect(
      classifyPeerPQProtection(
        peerWithFlags({
          rosenpass_enabled: false,
          pq_psk_mode: "off",
        } as Peer["local_flags"]),
      ),
    ).toBe("classical");
  });

  it("returns none when mode was never reported", () => {
    expect(
      classifyPeerPQProtection(
        peerWithFlags({
          rosenpass_enabled: false,
        } as Peer["local_flags"]),
      ),
    ).toBe("none");
    expect(classifyPeerPQProtection(peerWithFlags(undefined))).toBe("none");
  });

  it("returns classical for unknown mode strings", () => {
    expect(
      classifyPeerPQProtection(
        peerWithFlags({
          rosenpass_enabled: false,
          pq_psk_mode: "enforce",
        } as Peer["local_flags"]),
      ),
    ).toBe("classical");
  });

  it("returns rosenpass when Rosenpass is on and mode is off", () => {
    expect(
      classifyPeerPQProtection(
        peerWithFlags({
          rosenpass_enabled: true,
          rosenpass_permissive: false,
          pq_psk_mode: "off",
        } as Peer["local_flags"]),
      ),
    ).toBe("rosenpass");
  });
});

describe("peerPQProtectionFilterValue", () => {
  it("maps none to classical for filtering", () => {
    expect(peerPQProtectionFilterValue(peerWithFlags(undefined))).toBe(
      "classical",
    );
  });
});

describe("badge visibility helpers", () => {
  it("shows table badges only for pq modes with a label", () => {
    expect(peerShowsPQProtectionBadge("require")).toBe(true);
    expect(peerShowsPQProtectionBadge("auto")).toBe(true);
    expect(peerShowsPQProtectionBadge("rosenpass")).toBe(true);
    expect(peerShowsPQProtectionBadge("classical")).toBe(false);
    expect(peerShowsPQProtectionBadge("none")).toBe(false);
  });

  it("shows classical label on detail for off and unreported", () => {
    expect(peerShowsClassicalPQLabel("classical")).toBe(true);
    expect(peerShowsClassicalPQLabel("none")).toBe(true);
    expect(peerShowsClassicalPQLabel("auto")).toBe(false);
  });
});

describe("countPeersSummary", () => {
  it("aggregates connectivity and PQ counts", () => {
    const peers: Peer[] = [
      peerWithFlags(
        { rosenpass_enabled: false, pq_psk_mode: "require" } as Peer[
          "local_flags"
        ],
        { connected: true, approval_required: true },
      ),
      peerWithFlags(
        { rosenpass_enabled: false, pq_psk_mode: "auto" } as Peer["local_flags"],
        { connected: false, login_expired: true },
      ),
      peerWithFlags(
        {
          rosenpass_enabled: true,
          rosenpass_permissive: false,
          pq_psk_mode: "off",
        } as Peer["local_flags"],
        { connected: false },
      ),
      peerWithFlags(undefined, { connected: true }),
    ];

    expect(countPeersSummary(peers)).toEqual({
      online: 2,
      offline: 2,
      pqSecure: 1,
      pq: 1,
      rosenpass: 1,
      needsApproval: 1,
      loginExpired: 1,
    });
  });
});