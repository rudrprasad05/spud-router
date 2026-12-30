import { useMemo, useState } from "react";
import type { ColumnDef } from "@tanstack/react-table";
import { Radar } from "lucide-react";
import { toast } from "sonner";
import { DataTable } from "@/components/kana/data-table";
import {
  ErrorBanner,
  LoadingRows,
  Page,
  PageHeader,
} from "@/components/kana/page";
import { SpecList } from "@/components/kana/spec";
import { StatusBadge, ToneBadge } from "@/components/kana/status";
import { RelTime } from "@/components/kana/time";
import { SelectField, SpeedField, TextField } from "@/components/field";
import { Button } from "@/components/ui/button";
import { Switch } from "@/components/ui/switch";
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetFooter,
  SheetHeader,
  SheetTitle,
} from "@/components/ui/sheet";
import {
  api,
  deviceName,
  inside,
  ipToInt,
  setLimit,
  useDevices,
  useFlows,
  usePauses,
  type Config,
  type Device,
} from "@/lib/api";
import { useDraft } from "@/lib/draft";
import { formatBytes, formatRate, shortAge } from "@/lib/format";

const state = (d: Device, blocked: boolean, paused: boolean) =>
  blocked
    ? { tone: "destructive" as const, label: "Blocked" }
    : paused
      ? { tone: "warning" as const, label: "Paused" }
      : d.online
        ? { tone: "success" as const, label: "Online" }
        : {
            tone: "muted" as const,
            label: d.lastSeen
              ? `Offline · ${shortAge(d.lastSeen * 1000)}`
              : "Not confirmed",
          };

const slug = (s: string) =>
  s
    .replace(/[^a-zA-Z0-9]+/g, "-")
    .replace(/^-+|-+$/g, "")
    .slice(0, 63);

const filters = [
  {
    key: "state",
    label: "State",
    options: [
      { value: "online", label: "Online" },
      { value: "offline", label: "Offline" },
      { value: "new", label: "New" },
    ],
    match: (d: Device, v: string) =>
      v === "new"
        ? !d.known
        : v === "online"
          ? d.online && !d.repeater
          : !d.online,
  },
];

const SERVICE: Record<number, string> = {
  22: "SSH",
  53: "DNS",
  80: "Web",
  123: "Time",
  443: "Web",
  853: "DNS",
  993: "Mail",
  5223: "Push messages",
  5228: "Push messages",
};

function Connections({ id }: { id: string }) {
  const [all, setAll] = useState(false);
  const q = useFlows(id);
  return (
    <section aria-label="Connections now">
      <h3 className="mb-2 text-[13px] font-medium">Connections now</h3>
      {q.isError ? (
        <p className="text-xs text-muted-foreground">{q.error.message}</p>
      ) : !q.data ? (
        <LoadingRows rows={2} />
      ) : !q.data.length ? (
        <p className="text-xs text-muted-foreground">None.</p>
      ) : (
        <ul className="text-xs">
          {q.data.slice(0, all ? undefined : 8).map((f) => (
            <li
              key={`${f.ip}${f.to}${f.proto}${f.port}${f.in}`}
              className="flex gap-3 border-b py-1.5 last:border-0"
            >
              <span className="min-w-0 flex-1 break-all">
                {f.in ? "From " : ""}
                {f.name || f.to}
              </span>
              <span className="shrink-0 text-right text-muted-foreground">
                {(f.proto !== "icmp" && SERVICE[f.port]) ||
                  `${f.proto.toUpperCase()}${f.port ? ` ${f.port}` : ""}`}
                {f.count > 1 ? ` ×${f.count}` : ""}
                {f.down + f.up > 0 ? ` · ${formatBytes(f.down + f.up)}` : ""}
              </span>
            </li>
          ))}
        </ul>
      )}
      {!all && (q.data?.length ?? 0) > 8 ? (
        <Button
          variant="ghost"
          size="sm"
          className="mt-1"
          onClick={() => setAll(true)}
        >
          Show all {q.data?.length}
        </Button>
      ) : null}
    </section>
  );
}

function DeviceSheet({
  device,
  onClose,
}: {
  device: Device;
  onClose: () => void;
}) {
  const { config, edit } = useDraft();
  const devices = useDevices();
  const reserved = config?.reservations.find(
    (r) => r.mac === device.mac && !device.via,
  );
  const [name, setName] = useState(device.name);
  const [ip, setIp] = useState(reserved?.ip ?? "");
  const target = `device:${device.id}`;
  const limit = config?.limits.find((l) => l.target === target);
  const [down, setDown] = useState(limit?.down ?? 0);
  const [up, setUp] = useState(limit?.up ?? 0);
  const [busy, setBusy] = useState(false);
  const [single, setSingle] = useState(device.single);
  const network = config?.networks.find((n) => inside(n.address, ip));
  const taken = config?.reservations.find(
    (r) => r.ip === ip && r.mac !== device.mac,
  );
  const ipError = !ip
    ? ""
    : !network
      ? "This address is not in any of your networks."
      : network.address.split("/")[0] === ip
        ? "This is the router's own address."
        : taken
          ? `Already reserved for ${taken.name || taken.mac}.`
          : "";
  const canReserve = !device.via && !device.repeater;
  const save = async () => {
    setBusy(true);
    try {
      if (name !== device.name || !device.known)
        await api("PATCH", `devices/${encodeURIComponent(device.id)}`, {
          name: name.trim(),
        });
      if (single !== device.single)
        await api("PATCH", `devices/${encodeURIComponent(device.id)}`, {
          name: name.trim(),
          single,
        });
      const slower = down !== (limit?.down ?? 0) || up !== (limit?.up ?? 0);
      if (slower) edit((c) => setLimit(c, { target, down, up }));
      if (canReserve && ip !== (reserved?.ip ?? "")) {
        edit((c) => {
          const label = reserved?.name || slug(name || device.host);
          const free = !c.reservations.some(
            (r) =>
              r.mac !== device.mac &&
              r.name.toLowerCase() === label.toLowerCase(),
          );
          c.reservations = c.reservations.filter((r) => r.mac !== device.mac);
          if (ip)
            c.reservations.push({
              mac: device.mac,
              ip,
              name: free ? label : "",
            });
        });
        toast.info(
          "The reservation is in your draft. Review it to make it live.",
        );
      } else if (slower)
        toast.info(
          "The speed limit is in your draft. Review it to make it live.",
        );
      else toast.success("Saved");
      await devices.refetch();
      onClose();
    } catch (e) {
      toast.error((e as Error).message);
    }
    setBusy(false);
  };
  return (
    <Sheet open onOpenChange={(o) => !o && onClose()}>
      <SheetContent>
        <SheetHeader>
          <SheetTitle>{deviceName(device)}</SheetTitle>
          <SheetDescription>
            {device.repeater
              ? "Several devices share this hardware address, so it is a Wi-Fi repeater. Each device behind it is listed by its IP address."
              : device.via
                ? "This device is behind a Wi-Fi repeater. It is known only by its IP address, which may change."
                : device.randomized
                  ? "This device uses a private Wi-Fi address. It can come back as a new device."
                  : device.vendor || "Unknown maker"}
          </SheetDescription>
        </SheetHeader>
        <div className="flex flex-col gap-5 px-5">
          <TextField
            label="Name"
            value={name}
            onChange={setName}
            placeholder={device.host}
            maxLength={40}
          />
          {canReserve ? (
            <TextField
              label="Reserved address"
              mono
              value={ip}
              onChange={setIp}
              placeholder="None"
              error={ipError}
              hint={
                network && network.dhcp.mode !== "builtin"
                  ? "Another server gives out addresses on this network. Reserve it there too."
                  : config?.networks.length
                    ? "The router always gives this device the same address. Leave empty for any."
                    : "Add a network first, under Networks & DHCP."
              }
            />
          ) : null}
          {canReserve &&
          !ip &&
          device.ips[0] &&
          config?.networks.some((n) => inside(n.address, device.ips[0])) ? (
            <Button
              variant="outline"
              size="sm"
              className="self-start"
              onClick={() => setIp(device.ips[0])}
            >
              Reserve {device.ips[0]}
            </Button>
          ) : null}
          {!device.repeater ? (
            <div className="grid grid-cols-2 items-start gap-3">
              <SpeedField
                label="Download limit (Mbit/s)"
                kbit={down}
                onChange={setDown}
              />
              <SpeedField
                label="Upload limit (Mbit/s)"
                kbit={up}
                onChange={setUp}
              />
            </div>
          ) : null}
          {device.repeater || device.single ? (
            <SelectField
              label="Several addresses mean"
              value={single ? "one" : "many"}
              onChange={(v) => setSingle(v === "one")}
              options={[
                { value: "many", label: "A repeater with devices behind it" },
                { value: "one", label: "One device" },
              ]}
              hint="A server with several addresses is one device."
            />
          ) : null}
          <SpecList
            items={[
              ["IP address", device.ips.join(", ") || "None now"],
              ["Hardware address", device.mac],
              ["Reported name", device.host || "None"],
              ["Card", device.interface],
              [
                "First seen",
                <RelTime key="f" value={device.firstSeen * 1000} />,
              ],
              [
                "Last seen",
                <RelTime
                  key="l"
                  value={device.lastSeen ? device.lastSeen * 1000 : null}
                />,
              ],
              ["Received", formatBytes(device.down)],
              ["Sent", formatBytes(device.up)],
            ]}
          />
          <Connections id={device.id} />
        </div>
        <SheetFooter>
          <Button variant="outline" onClick={onClose}>
            Cancel
          </Button>
          <Button onClick={save} disabled={busy || !!ipError}>
            {device.known ? "Save" : "Save and mark as known"}
          </Button>
        </SheetFooter>
      </SheetContent>
    </Sheet>
  );
}

const toggleBlock = (c: Config, id: string) => {
  c.blocked = c.blocked.includes(id)
    ? c.blocked.filter((b) => b !== id)
    : [...c.blocked, id];
};

export function DevicesPage() {
  const q = useDevices();
  const { config, edit } = useDraft();
  const [open, setOpen] = useState<string | null>(null);
  const selected = q.data?.find((d) => d.id === open);
  const managed = config?.mode === "managed";
  const pauses = usePauses();
  const paused = useMemo(() => new Set(pauses.data?.now), [pauses.data]);
  const act = async (path: string, body: unknown, done: string) => {
    try {
      await api("POST", path, body);
      toast.success(done);
    } catch (e) {
      toast.error((e as Error).message);
    }
    await Promise.all([q.refetch(), pauses.refetch()]);
  };
  const waiting = q.data?.filter((d) => !d.known && !d.via) ?? [];
  const blocked = useMemo(() => new Set(config?.blocked), [config]);
  const reserved = useMemo(
    () => new Set(config?.reservations.map((r) => r.ip)),
    [config],
  );
  const columns = useMemo<ColumnDef<Device, unknown>[]>(
    () => [
      {
        id: "name",
        header: "Device",
        accessorFn: deviceName,
        cell: ({ row: { original: d } }) => (
          <div className="min-w-0">
            <div className="flex items-center gap-2 font-medium">
              <span className="truncate">{deviceName(d)}</span>
              {!d.known ? <ToneBadge tone="warning">New</ToneBadge> : null}
            </div>
            <div className="truncate text-xs text-muted-foreground">
              {d.randomized
                ? "Private Wi-Fi address"
                : d.vendor === deviceName(d)
                  ? "No name yet"
                  : d.vendor || "Unknown maker"}
            </div>
          </div>
        ),
      },
      {
        id: "state",
        header: "State",
        accessorFn: (d) => (d.online ? 1 : 0),
        cell: ({ row: { original: d } }) => (
          <StatusBadge
            status={state(d, blocked.has(d.id), paused.has(`device:${d.id}`))}
          />
        ),
      },
      {
        id: "ip",
        header: "Address",
        accessorFn: (d) => (d.ips[0] ? ipToInt(d.ips[0]) : 0),
        cell: ({ row: { original: d } }) => (
          <div>
            <div className="figures text-[13px]">
              {d.ips.join(", ") || "None"}
              {d.ips.some((i) => reserved.has(i)) ? (
                <span className="ml-1.5 font-sans text-xs text-muted-foreground">
                  reserved
                </span>
              ) : null}
            </div>
            <div className="figures text-[11px] text-muted-foreground">
              {d.via ? `via ${d.via}` : d.mac}
            </div>
          </div>
        ),
      },
      ...(managed
        ? ([
            {
              id: "rate",
              header: "Now",
              accessorFn: (d) => d.downRate + d.upRate,
              cell: ({ row: { original: d } }) => (
                <span className="figures text-xs">
                  {d.repeater ? "" : formatRate(d.downRate + d.upRate)}
                </span>
              ),
            },
            {
              id: "total",
              header: "Total",
              accessorFn: (d) => d.down + d.up,
              cell: ({ row: { original: d } }) => (
                <span className="figures text-xs">
                  {d.repeater ? "" : formatBytes(d.down + d.up)}
                </span>
              ),
            },
          ] as ColumnDef<Device, unknown>[])
        : []),
    ],
    [blocked, paused, reserved, managed],
  );
  const scan = async () => {
    try {
      await api("POST", "scan");
      toast.info(
        "Looking at every address. New devices appear within a minute.",
      );
    } catch (e) {
      toast.error((e as Error).message);
    }
  };
  return (
    <Page wide>
      <PageHeader
        title="Devices"
        description="Everything seen on your home networks. Devices appear by themselves."
        actions={
          <Button variant="outline" onClick={scan}>
            <Radar /> Scan now
          </Button>
        }
      />
      {q.isError ? (
        <ErrorBanner message={q.error.message} onRetry={() => q.refetch()} />
      ) : null}
      {config && managed ? (
        <div className="flex flex-wrap items-center gap-x-6 gap-y-3 rounded-lg border bg-card p-4 text-[13px]">
          <label className="flex min-w-0 flex-1 items-center gap-3">
            <Switch
              checked={config.askNew}
              onCheckedChange={(on) => edit((c) => void (c.askNew = on))}
            />
            <span>
              New devices wait for your approval
              <span className="block text-xs text-muted-foreground">
                Until then they reach only this router. Phones with a private
                Wi-Fi address may ask again.
              </span>
            </span>
          </label>
          {waiting.length ? (
            <Button
              variant="outline"
              size="sm"
              onClick={() =>
                void act(
                  "devices/accept",
                  { ids: waiting.map((d) => d.id), known: true },
                  "All listed devices are known now.",
                )
              }
            >
              Accept {waiting.length} new{" "}
              {waiting.length === 1 ? "device" : "devices"}
            </Button>
          ) : null}
        </div>
      ) : null}
      {q.data ? (
        <DataTable
          label="Devices"
          columns={columns}
          data={q.data}
          getRowId={(d) => d.id}
          rowLabel={deviceName}
          searchText={(d) =>
            [deviceName(d), d.host, d.vendor, d.mac, ...d.ips].join(" ")
          }
          searchPlaceholder="Name, address or maker"
          filters={filters}
          onView={(d) => setOpen(d.id)}
          rowActions={(d) => [
            ...(!d.known
              ? [
                  {
                    label: "Accept",
                    onSelect: () =>
                      void act(
                        "devices/accept",
                        { ids: [d.id], known: true },
                        `${deviceName(d)} is known now.`,
                      ),
                  },
                ]
              : []),
            ...(managed && !d.repeater
              ? pauses.data && `device:${d.id}` in pauses.data.byHand
                ? [
                    {
                      label: "Resume internet",
                      onSelect: () =>
                        void act(
                          "pause",
                          { target: `device:${d.id}`, resume: true },
                          "Internet is back.",
                        ),
                    },
                  ]
                : [
                    { label: "Pause internet for 1 hour", minutes: 60 },
                    { label: "Pause internet until resumed", minutes: 0 },
                  ].map(({ label, minutes }) => ({
                    label,
                    onSelect: () =>
                      void act(
                        "pause",
                        { target: `device:${d.id}`, minutes },
                        `Internet is paused for ${deviceName(d)}.`,
                      ),
                  }))
              : []),
            ...(!d.online && !d.via
              ? [
                  {
                    label: "Wake up",
                    onSelect: () =>
                      void act(
                        "tools/wake",
                        { id: d.id },
                        "Wake signal sent. The device must allow it in its settings.",
                      ),
                  },
                ]
              : []),
            // Blocking a repeater's own address would cut off everything behind it.
            ...(d.repeater
              ? []
              : [
                  {
                    label: blocked.has(d.id) ? "Unblock" : "Block",
                    destructive: !blocked.has(d.id),
                    onSelect: () => edit((c) => toggleBlock(c, d.id)),
                  },
                ]),
            ...(!d.online
              ? [
                  {
                    label: "Forget",
                    onSelect: () =>
                      void api(
                        "DELETE",
                        `devices/${encodeURIComponent(d.id)}`,
                      ).then(
                        () => q.refetch(),
                        (e) => toast.error(e.message),
                      ),
                  },
                ]
              : []),
          ]}
          empty={{
            title: "No devices yet",
            description:
              "Devices show up when a card has the LAN role and something on it talks.",
          }}
          renderCard={(d) => (
            <div className="flex flex-col items-start gap-1.5">
              <div className="flex items-center gap-2 font-medium">
                {deviceName(d)}
                {!d.known ? <ToneBadge tone="warning">New</ToneBadge> : null}
              </div>
              <StatusBadge
                status={state(
                  d,
                  blocked.has(d.id),
                  paused.has(`device:${d.id}`),
                )}
              />
              <span className="figures break-all text-xs text-muted-foreground">
                {d.ips.join(", ") || d.mac}
              </span>
            </div>
          )}
        />
      ) : q.isPending ? (
        <LoadingRows />
      ) : null}
      {selected ? (
        <DeviceSheet
          key={selected.id}
          device={selected}
          onClose={() => setOpen(null)}
        />
      ) : null}
    </Page>
  );
}
