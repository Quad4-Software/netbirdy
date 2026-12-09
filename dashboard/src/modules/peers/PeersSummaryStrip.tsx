import { cn } from "@utils/helpers";
import { PeersSummaryCounts } from "@/modules/peer/pqProtection";

type Props = {
  counts: PeersSummaryCounts;
  className?: string;
};

type StatProps = {
  label: string;
  value: number;
  valueClassName?: string;
};

function SummaryStat({ label, value, valueClassName }: Readonly<StatProps>) {
  return (
    <span className={"inline-flex items-baseline gap-1.5 text-xs"}>
      <span className={"text-nb-gray-400 whitespace-nowrap"}>{label}</span>
      <span
        className={cn(
          "font-medium text-nb-gray-200 tabular-nums",
          valueClassName,
        )}
      >
        {value}
      </span>
    </span>
  );
}

export function PeersSummaryStrip({ counts, className }: Readonly<Props>) {
  return (
    <div
      className={cn(
        "flex flex-wrap items-center gap-x-4 gap-y-2 px-1 pb-3",
        className,
      )}
      data-testid={"peers-summary-strip"}
    >
      <SummaryStat label={"Online"} value={counts.online} />
      <SummaryStat label={"Offline"} value={counts.offline} />
      <SummaryStat
        label={"PQ Secure"}
        value={counts.pqSecure}
        valueClassName={"text-green-600 dark:text-green-400"}
      />
      <SummaryStat
        label={"PQ"}
        value={counts.pq}
        valueClassName={"text-netbirdy-500"}
      />
      <SummaryStat label={"Rosenpass"} value={counts.rosenpass} />
      <SummaryStat
        label={"Needs approval"}
        value={counts.needsApproval}
        valueClassName={
          counts.needsApproval > 0 ? "text-yellow-500" : undefined
        }
      />
      <SummaryStat
        label={"Login expired"}
        value={counts.loginExpired}
        valueClassName={counts.loginExpired > 0 ? "text-red-500" : undefined}
      />
    </div>
  );
}