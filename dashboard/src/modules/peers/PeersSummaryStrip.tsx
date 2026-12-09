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
    <div
      className={
        "min-w-0 rounded-lg border border-nb-gray-900/80 bg-nb-gray-940/80 px-3 py-2.5"
      }
    >
      <div className={"truncate text-[11px] font-medium text-nb-gray-400"}>
        {label}
      </div>
      <div
        className={cn(
          "mt-0.5 text-lg font-medium leading-none tabular-nums tracking-tight text-nb-gray-100",
          valueClassName,
        )}
      >
        {value}
      </div>
    </div>
  );
}

export function PeersSummaryStrip({ counts, className }: Readonly<Props>) {
  return (
    <div
      className={cn(
        "mt-4 grid w-full grid-cols-2 gap-2 px-4 pb-1 sm:grid-cols-3 sm:px-6 md:px-8 lg:grid-cols-4 xl:grid-cols-7",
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
