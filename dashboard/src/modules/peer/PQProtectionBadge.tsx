import FullTooltip from "@components/FullTooltip";
import { cn } from "@utils/helpers";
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
  size?: "default" | "xs";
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

function toneForKind(kind: PQProtectionKind): string {
  switch (kind) {
    case "require":
      return "text-green-500 dark:text-green-400";
    case "auto":
      return "text-netbirdy-500";
    case "rosenpass":
      return "text-nb-gray-300";
    default:
      return "text-nb-gray-400";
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

  const compact = size === "xs";
  const displayKind =
    peerShowsClassicalPQLabel(kind) && showClassical ? "classical" : kind;

  return (
    <FullTooltip content={tooltipForKind(kind, peer)} delayDuration={200}>
      <span
        className={cn(
          "inline-flex shrink-0 items-center gap-1 font-medium leading-none",
          compact ? "text-[11px]" : "text-xs",
          toneForKind(displayKind),
          className,
        )}
      >
        {iconForKind(displayKind, compact ? 13 : 14)}
        {labelForKind(displayKind)}
      </span>
    </FullTooltip>
  );
}
