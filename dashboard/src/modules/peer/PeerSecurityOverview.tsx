import Card from "@components/Card";
import { Label } from "@components/Label";
import { Shield } from "lucide-react";
import { Peer } from "@/interfaces/Peer";
import {
  classifyPeerPQProtection,
  peerShowsClassicalPQLabel,
} from "@/modules/peer/pqProtection";
import { PQProtectionBadge } from "@/modules/peer/PQProtectionBadge";

type Props = {
  peer: Peer;
};

function pqModeText(peer: Peer): string {
  const kind = classifyPeerPQProtection(peer);
  if (kind === "rosenpass") {
    return "Rosenpass (deprecated)";
  }
  if (kind === "require") {
    return "PQ Secure (require)";
  }
  if (kind === "auto") {
    return "PQ (auto)";
  }
  if (kind === "classical") {
    return "Classical (off)";
  }
  if (peerShowsClassicalPQLabel(kind)) {
    return "Classical (not reported by agent)";
  }
  return "Classical";
}

export function PeerSecurityOverview({ peer }: Readonly<Props>) {
  const rosenpassEnabled = peer.local_flags?.rosenpass_enabled ?? false;

  return (
    <div>
      <Label>Security</Label>
      <Card className={"w-full mt-3"}>
        <Card.List>
          <Card.ListItem
            label={
              <>
                <Shield size={16} className={"shrink-0"} />
                Post-quantum protection
              </>
            }
            value={
              <div className={"flex flex-wrap gap-2"}>
                <PQProtectionBadge peer={peer} showClassical />
              </div>
            }
          />
          <Card.ListItem
            label={"PQ mode"}
            tooltip={false}
            value={pqModeText(peer)}
          />
          <Card.ListItem
            label={"Rosenpass"}
            tooltip={false}
            value={rosenpassEnabled ? "Enabled (deprecated)" : "Disabled"}
          />
          <Card.ListItem
            label={"SSH allowed on peer"}
            tooltip={false}
            value={peer.ssh_enabled ? "Yes" : "No"}
          />
        </Card.List>
      </Card>
    </div>
  );
}