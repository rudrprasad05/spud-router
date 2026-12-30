import { useMemo, useState } from "react";
import { Link, useNavigate } from "react-router";
import { ArrowRight } from "lucide-react";
import {
  ErrorBanner,
  LoadingRows,
  Page,
  PageHeader,
  Panel,
  Segmented,
  StatCard,
} from "@/components/kana/page";
import { LineChart } from "@/components/kana/line-chart";
import { SpecList } from "@/components/kana/spec";
import { StatusBadge, StatusDot } from "@/components/kana/status";
import { Button } from "@/components/ui/button";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import {
  deviceName,
  useConfig,
  useDevices,
  useEvents,
  useInterfaces,
  useStatus,
  useTraffic,
  useWan,
} from "@/lib/api";
import { formatRate, formatUptime } from "@/lib/format";
import { RelTime } from "@/components/kana/time";

const RANGES = ["10m", "24h", "30d"] as const;

function Traffic() {
  const [range, setRange] = useState<(typeof RANGES)[number]>("10m");
  const [pick, setPick] = useState("");
  const ifs = useInterfaces().data;
  const traffic = useTraffic(range);
  const cards = (ifs ?? []).filter((i) => traffic.data?.rx[i.name]);
  const active = useWan().data?.find((w) => w.active)?.interface;
  const wan = cards.find((i) => i.name === active);
  const name = cards.some((c) => c.name === pick)
    ? pick
    : (wan ?? cards[0])?.name;
  const down = useMemo(
    () => (name && traffic.data?.rx[name]) || [],
    [name, traffic.data],
  );
  const up = useMemo(
    () => (name && traffic.data?.tx[name]) || [],
    [name, traffic.data],
  );
  return (
    <Panel
      title="Traffic"
      description={
        name
          ? `Now ${formatRate(down.at(-1))} in, ${formatRate(up.at(-1))} out`
          : undefined
      }
      actions={
        <div className="flex flex-wrap justify-end gap-2">
          <Select value={name ?? ""} onValueChange={setPick}>
            <SelectTrigger
              aria-label="Network card"
              className="figures w-auto min-w-28"
            >
              <SelectValue placeholder="Card" />
            </SelectTrigger>
            <SelectContent>
              {cards.map((c) => (
                <SelectItem key={c.name} value={c.name}>
                  {c.name}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
          <Segmented
            label="Time range"
            value={range}
            onChange={setRange}
            options={RANGES}
          />
        </div>
      }
    >
      {name && (traffic.data?.times.length ?? 0) > 1 ? (
        <LineChart
          label={`Traffic on ${name}`}
          times={traffic.data!.times}
          series={[
            { label: "In", values: down, color: "primary" },
            { label: "Out", values: up, color: "success" },
          ]}
          format={formatRate}
          gapMs={{ "10m": 10_000, "24h": 180_000, "30d": 10_800_000 }[range]}
          height={220}
        />
      ) : (
        <p className="py-10 text-center text-[13px] text-muted-foreground">
          {range === "30d"
            ? "The first points appear after two hours."
            : range === "24h"
              ? "The first points appear after two minutes."
              : "Collecting the first samples…"}
        </p>
      )}
    </Panel>
  );
}

export function OverviewPage() {
  const status = useStatus();
  const devices = useDevices().data;
  const config = useConfig().data;
  const events = useEvents().data;
  const go = useNavigate();
  const s = status.data;
  const wans = useWan().data;
  const active = wans?.find((w) => w.active);
  const lat = s?.latency.find((l) => l.interface === active?.interface);
  const online = devices?.filter((d) => d.online && !d.repeater);
  const fresh = devices?.filter((d) => !d.known).length ?? 0;
  const top = [...(online ?? [])]
    .sort((a, b) => b.downRate + b.upRate - a.downRate - a.upRate)
    .slice(0, 6)
    .filter((d) => d.downRate + d.upRate > 0);
  const managed = s?.mode === "managed";
  const internet = !wans
    ? { tone: undefined, text: "…" }
    : !active
      ? { tone: "destructive" as const, text: "No link" }
      : !active.internet
        ? { tone: "destructive" as const, text: "Offline" }
        : !lat
          ? { tone: undefined, text: "Checking" }
          : lat.loss >= 100
            ? { tone: "destructive" as const, text: "Offline" }
            : lat.loss > 5
              ? { tone: "warning" as const, text: "Unstable" }
              : { tone: "success" as const, text: "Online" };
  return (
    <Page wide>
      <PageHeader
        title="Overview"
        description={s ? `Running for ${formatUptime(s.uptime)}` : undefined}
        actions={
          s ? (
            <StatusBadge
              status={
                managed
                  ? { tone: "success", label: "Managing" }
                  : { tone: "muted", label: "Observing only" }
              }
            />
          ) : null
        }
      />
      {status.isError && !s ? (
        <ErrorBanner
          message={status.error.message}
          onRetry={() => status.refetch()}
        />
      ) : null}
      {s && !managed ? (
        <div className="flex flex-wrap items-center gap-4 rounded-lg border bg-card p-5">
          <div className="min-w-0 flex-1">
            <h2 className="text-base">Your router settings are untouched</h2>
            <p className="max-w-2xl text-[13px] text-muted-foreground">
              spudrouter is only watching. Answer a few questions, and let it
              take over when you are ready. You see every change first, and it
              undoes itself unless you confirm it.
            </p>
          </div>
          <Button onClick={() => go("/start")}>
            Set up <ArrowRight />
          </Button>
        </div>
      ) : null}
      <div className="grid gap-4 sm:grid-cols-2 xl:grid-cols-4">
        <StatCard
          label="Internet"
          value={internet.text}
          tone={internet.tone}
          hint={
            active
              ? `Through ${active.name}${lat && lat.loss < 100 ? ` · ${lat.ms.toFixed(0)} ms · ${lat.loss.toFixed(0)}% loss` : ""}`
              : "No connected card has a route to the internet"
          }
          onClick={() => go("/internet")}
        />
        <StatCard
          label="Devices online"
          value={online?.length ?? "…"}
          hint={
            devices
              ? `${devices.filter((d) => !d.repeater).length} seen in total`
              : undefined
          }
          onClick={() => go("/devices?state=online")}
        />
        <StatCard
          label="New devices"
          value={devices ? fresh : "…"}
          tone={fresh ? "warning" : undefined}
          hint={fresh ? "Name them, or block them" : "Nothing to check"}
          onClick={() => go("/devices?state=new")}
        />
        <StatCard
          label="Connections"
          value={
            s?.connections
              ? s.connections.used.toLocaleString()
              : s
                ? "Not tracked"
                : "…"
          }
          tone={
            s?.connections && s.connections.used > s.connections.limit * 0.8
              ? "warning"
              : undefined
          }
          hint={
            s?.connections
              ? `of ${s.connections.limit.toLocaleString()} possible`
              : undefined
          }
        />
      </div>
      <Traffic />
      <div className="grid gap-6 lg:grid-cols-2">
        <Panel title="Most active devices">
          {!managed ? (
            <p className="text-[13px] text-muted-foreground">
              Traffic per device is measured once spudrouter manages the
              firewall.
            </p>
          ) : top.length ? (
            <SpecList
              items={top.map((d) => [
                deviceName(d) + (d.ips[0] ? ` (${d.ips[0]})` : ""),
                `${formatRate(d.downRate)} in, ${formatRate(d.upRate)} out`,
              ])}
            />
          ) : (
            <p className="text-[13px] text-muted-foreground">
              No device is using the internet right now.
            </p>
          )}
        </Panel>
        <Panel title="Services">
          {s && config ? (
            <SpecList
              items={[
                ["Routing", s.forwarding ? "On" : "Off on this host"],
                ["Firewall", managed ? "spudrouter" : "Host"],
                [
                  "DHCP",
                  s.engine.dhcpRunning
                    ? "Built-in, running"
                    : managed
                      ? "Another server"
                      : "Host",
                ],
                [
                  "DNS",
                  s.engine.dnsRunning
                    ? "Built-in, running"
                    : managed
                      ? "Another server"
                      : "Host",
                ],
                ["Networks", config.networks.length],
              ]}
            />
          ) : (
            <LoadingRows />
          )}
        </Panel>
      </div>
      <Panel
        title="Recent activity"
        actions={
          <Button asChild variant="ghost" size="sm">
            <Link to="/activity">All activity</Link>
          </Button>
        }
      >
        {events?.length ? (
          <ul className="flex flex-col gap-2 text-[13px]">
            {events.slice(0, 6).map((e, i) => (
              <li key={i} className="flex items-baseline gap-2.5">
                <StatusDot
                  status={{
                    tone:
                      e.level === "error"
                        ? "destructive"
                        : e.level === "warning"
                          ? "warning"
                          : "muted",
                  }}
                />
                <span className="min-w-0 flex-1 break-words">{e.text}</span>
                <RelTime
                  value={e.at * 1000}
                  className="shrink-0 text-xs text-muted-foreground"
                />
              </li>
            ))}
          </ul>
        ) : (
          <p className="text-[13px] text-muted-foreground">
            Nothing has happened yet.
          </p>
        )}
      </Panel>
    </Page>
  );
}
