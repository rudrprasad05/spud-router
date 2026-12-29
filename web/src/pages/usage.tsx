import { useMemo, useState } from "react";
import {
  ErrorBanner,
  LoadingRows,
  Page,
  PageHeader,
  Panel,
  Segmented,
} from "@/components/kana/page";
import { LineChart } from "@/components/kana/line-chart";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { deviceName, useDevices, useUsage, useWan } from "@/lib/api";
import { useDraft } from "@/lib/draft";
import { formatGB } from "@/lib/format";

const RANGES = ["Today", "7 days", "30 days", "90 days"] as const;
const LENGTH = { Today: 1, "7 days": 7, "30 days": 30, "90 days": 90 };
const COLORS = ["primary", "warning", "success", "muted"] as const;

export function UsagePage() {
  const [range, setRange] = useState<(typeof RANGES)[number]>("30 days");
  const q = useUsage(LENGTH[range]);
  const devices = useDevices().data;
  const wans = useWan().data;
  const { config } = useDraft();
  const cards = useMemo(() => {
    const seen = new Set<string>();
    q.data?.days.forEach((d) =>
      Object.keys(d.cards).forEach((c) => seen.add(c)),
    );
    Object.values(q.data?.devices ?? {}).forEach((d) =>
      Object.keys(d).forEach((c) => seen.add(c)),
    );
    // Same order as under Internet, so colours stay with their connection.
    const order = wans?.map((w) => w.mac) ?? [];
    return [...seen].sort((a, b) => order.indexOf(a) - order.indexOf(b));
  }, [q.data, wans]);
  const cardName = (mac: string) =>
    wans?.find((w) => w.mac === mac)?.name ??
    config?.wans.find((w) => w.mac === mac)?.name ??
    mac;
  const rows = Object.entries(q.data?.devices ?? {})
    .map(([id, by]) => ({
      id,
      by,
      total: Object.values(by).reduce((n, b) => n + b.down + b.up, 0),
    }))
    .sort((a, b) => b.total - a.total);
  const days = q.data?.days ?? [];
  const sum = (mac: string) =>
    days.reduce(
      (n, d) => n + (d.cards[mac]?.down ?? 0) + (d.cards[mac]?.up ?? 0),
      0,
    );
  return (
    <Page wide>
      <PageHeader
        title="Data usage"
        description="Received and sent together. Traffic inside your home is not counted."
        actions={
          <Segmented
            label="Period"
            value={range}
            onChange={setRange}
            options={RANGES}
          />
        }
      />
      {q.isError ? (
        <ErrorBanner message={q.error.message} onRetry={() => q.refetch()} />
      ) : null}
      {q.isPending ? <LoadingRows /> : null}
      <Panel
        title="Per connection"
        description={
          cards.map((c) => `${cardName(c)} ${formatGB(sum(c))}`).join(" · ") ||
          "Nothing measured yet."
        }
      >
        {days.length > 1 && cards.length ? (
          <LineChart
            label="Data per day"
            times={days.map((d) => new Date(`${d.day}T12:00`).getTime())}
            series={cards.slice(0, 4).map((c, i) => ({
              label: cardName(c),
              color: COLORS[i],
              values: days.map(
                (d) => (d.cards[c]?.down ?? 0) + (d.cards[c]?.up ?? 0),
              ),
            }))}
            format={formatGB}
            fill={cards.length === 1}
            height={220}
          />
        ) : (
          <p className="text-[13px] text-muted-foreground">
            Everything that passed the card, including this router&apos;s own
            traffic.
          </p>
        )}
      </Panel>
      <Panel title="Per device">
        {rows.length ? (
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>Device</TableHead>
                {cards.map((c) => (
                  <TableHead key={c} className="text-right">
                    {cardName(c)}
                  </TableHead>
                ))}
                <TableHead className="text-right">Total</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {rows.map((r) => {
                const d = devices?.find((x) => x.id === r.id);
                return (
                  <TableRow key={r.id}>
                    <TableCell className="font-medium">
                      {d ? deviceName(d) : r.id.replace(/^ip:/, "")}
                    </TableCell>
                    {cards.map((c) => (
                      <TableCell key={c} className="figures text-right">
                        {r.by[c] ? formatGB(r.by[c].down + r.by[c].up) : "0"}
                      </TableCell>
                    ))}
                    <TableCell className="figures text-right">
                      {formatGB(r.total)}
                    </TableCell>
                  </TableRow>
                );
              })}
            </TableBody>
          </Table>
        ) : (
          <p className="text-[13px] text-muted-foreground">
            {config?.mode === "managed"
              ? "No device has used the internet in this period."
              : "Traffic per device is measured once spudrouter manages the firewall."}
          </p>
        )}
      </Panel>
    </Page>
  );
}
