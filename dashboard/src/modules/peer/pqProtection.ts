import { Peer } from "@/interfaces/Peer";

export type PQProtectionKind =
  | "none"
  | "classical"
  | "auto"
  | "require"
  | "rosenpass";

export type PQProtectionFilterValue =
  | "classical"
  | "auto"
  | "require"
  | "rosenpass";

/**
 * classifyPeerPQProtection reports how this peer protects tunnel preshared keys.
 * Unknown pq_psk_mode values are classical so the UI does not overclaim PQ.
 */
export function classifyPeerPQProtection(peer: Peer): PQProtectionKind {
  const flags = peer.local_flags;
  if (flags?.rosenpass_enabled) {
    return "rosenpass";
  }

  const mode = flags?.pq_psk_mode;
  if (mode === "require") {
    return "require";
  }
  if (mode === "auto") {
    return "auto";
  }
  if (mode === "off") {
    return "classical";
  }
  if (mode === undefined || mode === "") {
    return "none";
  }
  return "classical";
}

export function peerPQProtectionFilterValue(
  peer: Peer,
): PQProtectionFilterValue {
  const kind = classifyPeerPQProtection(peer);
  if (kind === "none") {
    return "classical";
  }
  return kind;
}

export function peerShowsPQProtectionBadge(kind: PQProtectionKind): boolean {
  return kind === "require" || kind === "auto" || kind === "rosenpass";
}

export function peerShowsClassicalPQLabel(kind: PQProtectionKind): boolean {
  return kind === "none" || kind === "classical";
}

export type PeersSummaryCounts = {
  online: number;
  offline: number;
  pqSecure: number;
  pq: number;
  rosenpass: number;
  needsApproval: number;
  loginExpired: number;
};

export function countPeersSummary(peers: Peer[]): PeersSummaryCounts {
  let online = 0;
  let offline = 0;
  let pqSecure = 0;
  let pq = 0;
  let rosenpass = 0;
  let needsApproval = 0;
  let loginExpired = 0;

  for (const peer of peers) {
    if (peer.connected) {
      online++;
    } else {
      offline++;
    }
    const kind = classifyPeerPQProtection(peer);
    if (kind === "require") {
      pqSecure++;
    } else if (kind === "auto") {
      pq++;
    } else if (kind === "rosenpass") {
      rosenpass++;
    }
    if (peer.approval_required) {
      needsApproval++;
    }
    if (peer.login_expired) {
      loginExpired++;
    }
  }

  return {
    online,
    offline,
    pqSecure,
    pq,
    rosenpass,
    needsApproval,
    loginExpired,
  };
}