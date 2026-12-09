import Badge, { BadgeVariants } from "@components/Badge";
import FullTooltip from "@components/FullTooltip";
import { Shield, ShieldAlert, ShieldCheck } from "lucide-react";
import * as React from "react";
import { Peer } from "@/interfaces/Peer";
import {
  classifyPeerPQProtection,
  peerShowsClassicalPQLabel,
  peerShowsPQProtectionBadge,
  PQProtectionKind,
} from "@/modules/peer/pqProtection";

type Props = {
  peer: Peer;
  size?: BadgeVariants["size"];
  showClassical?: boolean;
  className?: string;
};

function builtInModeLabel(mode: string | undefined): string {
  if (mode === "require") {
    return "PQ Secure (require)";
  }
  if (mode === "auto") {
    return "PQ (auto)";
  }
  if (mode === "off") {
    return "off";
  }
  return mode ?? "not reported";
}

function tooltipForKind(kind: PQProtectionKind, peer: Peer): React.ReactNode {
  const mode = peer.local_flags?.pq_psk_mode;

  if (kind === "require") {
    return (
      <div className={"text-xs max-w-xs"}>
        This peer requires the built-in ML-KEM-1024 preshared-key exchange and
        refuses tunnels that cannot complete it.
      </div>
    );
  }

  if (kind === "auto") {
    return (
      <div className={"text-xs max-w-xs"}>
        This peer uses the built-in post-quantum preshared-key exchange when the
        other side supports it, otherwise the tunnel is classical.
      </div>
    );
  }

  if (kind === "rosenpass") {
    const builtIn = mode && mode !== "off";
    return (
      <div className={"text-xs max-w-xs"}>
        Rosenpass is deprecated and the built-in exchange is preferred.
        {builtIn ? (
          <>
            {" "}
            Rosenpass owns the preshared key on this peer. Built-in mode is set
            to {builtInModeLabel(mode)} but does not run while Rosenpass is
            enabled.
          </>
        ) : (
          <> Rosenpass owns the preshared key for this peer.</>
        )}
      </div>
    );
  }

  if (kind === "classical" || kind === "none") {
    return (
      <div className={"text-xs max-w-xs"}>
        This peer uses a classical WireGuard handshake without the built-in
        post-quantum preshared-key exchange.
      </div>
    );
  }

  return null;
}

function labelForKind(kind: PQProtectionKind): string {
  switch (kind) {
    case "require":
      return "PQ Secure";
    case "auto":
      return "PQ";
    case "rosenpass":
      return "Rosenpass";
    case "classical":
    case "none":
      return "Classical";
    default:
      return "Classical";
  }
}

function variantForKind(kind: PQProtectionKind): BadgeVariants["variant"] {
  switch (kind) {
    case "require":
      return "green";
    case "auto":
      return "netbirdy";
    case "rosenpass":
    case "classical":
    case "none":
      return "gray";
    default:
      return "gray";
  }
}

function iconForKind(kind: PQProtectionKind, iconSize: number) {
  switch (kind) {
    case "require":
      return <ShieldCheck size={iconSize} className={"shrink-0"} />;
    case "auto":
      return <Shield size={iconSize} className={"shrink-0"} />;
    case "rosenpass":
      return <ShieldAlert size={iconSize} className={"shrink-0"} />;
    default:
      return null;
  }
}

export function PQProtectionBadge({
  peer,
  size = "default",
  showClassical = false,
  className,
}: Readonly<Props>) {
  const kind = classifyPeerPQProtection(peer);
  const showBadge =
    peerShowsPQProtectionBadge(kind) ||
    (showClassical && peerShowsClassicalPQLabel(kind));

  if (!showBadge) {
    return null;
  }

  const iconSize = size === "xs" ? 10 : 12;
  const displayKind =
    peerShowsClassicalPQLabel(kind) && showClassical ? "classical" : kind;

  return (
    <FullTooltip content={tooltipForKind(kind, peer)} delayDuration={200}>
      <Badge
        variant={variantForKind(displayKind)}
        size={size}
        className={className}
      >
        {iconForKind(displayKind, iconSize)}
        {labelForKind(displayKind)}
      </Badge>
    </FullTooltip>
  );
}