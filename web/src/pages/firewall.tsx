import { useState } from "react";
import { toast } from "sonner";
import { ArrowDown, ArrowUp, Trash2 } from "lucide-react";
import { LoadingRows, Page, PageHeader, Panel } from "@/components/kana/page";
import { SelectField, TextField } from "@/components/field";
import { Button } from "@/components/ui/button";
import { Switch } from "@/components/ui/switch";
import {
  deviceName,
  inside,
  portRange,
  useDevices,
  useExposure,
  validPorts,
  type Exposure,
  type Rule,
  api,
  useShield,
} from "@/lib/api";
import { useDraft } from "@/lib/draft";
import { shortAge } from "@/lib/format";
import { cn } from "@/lib/utils";

const PROTO = [
  { value: "tcp", label: "TCP" },
  { value: "udp", label: "UDP" },
];
const port = (s: string) =>
  /^\d{1,5}$/.test(s) && Number(s) >= 1 && Number(s) <= 65535
    ? Number(s)
    : null;

function Row({
  children,
  label,
  onRemove,
  off,
  onToggle,
  extra,
}: {
  children: React.ReactNode;
  label: string;
  onRemove: () => void;
  off?: boolean;
  onToggle?: (on: boolean) => void;
  extra?: React.ReactNode;
}) {
  return (
    <li className="flex flex-wrap items-center justify-end gap-x-3 gap-y-1 border-b py-2 text-[13px] last:border-0">
      <div className={cn("min-w-0 grow basis-40", off && "opacity-50")}>
        {children}
      </div>
      {extra}
      {onToggle ? (
        <Switch
          aria-label={`Use ${label}`}
          checked={!off}
          onCheckedChange={onToggle}
        />
      ) : null}
      <Button
        variant="ghost"
        size="icon"
        aria-label={`Remove ${label}`}
        onClick={onRemove}
      >
        <Trash2 />
      </Button>
    </li>
  );
}

function AddForward() {
  const { config, edit } = useDraft();
  const empty = {
    name: "",
    proto: "tcp",
    port: "",
    toIp: "",
    toPort: "",
    source: "",
  };
  const [f, setF] = useState(empty);
  const set = (p: Partial<typeof f>) => setF((v) => ({ ...v, ...p }));
  const from = portRange(f.port);
  const isRange = !!from && from[1] > from[0];
  const to = f.toPort && !isRange ? port(f.toPort) : from?.[0];
  const badIp =
    !!f.toIp && !config?.networks.some((n) => inside(n.address, f.toIp));
  return (
    <form
      className="mt-4 grid items-start gap-3 sm:grid-cols-6"
      onSubmit={(e) => {
        e.preventDefault();
        edit(
          (c) =>
            void c.forwards.push({
              name: f.name.trim(),
              proto: f.proto,
              port: from![0],
              portEnd: isRange ? from![1] : 0,
              toIp: f.toIp,
              toPort: to!,
              source: f.source.trim(),
              off: false,
            }),
        );
        setF(empty);
      }}
    >
      <div className="sm:col-span-2">
        <TextField
          label="Name"
          value={f.name}
          onChange={(name) => set({ name })}
          required
          maxLength={40}
        />
      </div>
      <div className="sm:col-span-2">
        <SelectField
          label="Protocol"
          value={f.proto}
          onChange={(proto) => set({ proto })}
          options={[...PROTO, { value: "both", label: "TCP and UDP" }]}
        />
      </div>
      <div className="sm:col-span-2">
        <TextField
          label="Port or range"
          mono
          value={f.port}
          onChange={(v) => set({ port: v })}
          placeholder="8000-8010"
        />
      </div>
      <div className="sm:col-span-2">
        <TextField
          label="To device"
          mono
          value={f.toIp}
          onChange={(toIp) => set({ toIp })}
          placeholder="192.168.1.20"
          error={badIp ? "Not in any of your networks." : undefined}
        />
      </div>
      <div className="sm:col-span-2">
        <TextField
          label="Device port"
          mono
          inputMode="numeric"
          value={isRange ? "" : f.toPort}
          disabled={isRange}
          onChange={(toPort) => set({ toPort })}
          placeholder={isRange ? "Same" : f.port || "Same"}
        />
      </div>
      <div className="sm:col-span-2">
        <TextField
          label="Only from"
          mono
          value={f.source}
          onChange={(source) => set({ source })}
          placeholder="Everybody"
          hint="An address, or a network such as 198.51.100.0/24."
        />
      </div>
      <div className="sm:col-span-6">
        <Button
          type="submit"
          variant="outline"
          disabled={!f.name || !from || !to || !f.toIp || badIp}
        >
          Add port forward
        </Button>
      </div>
    </form>
  );
}

const PROTOCOLS = [
  { value: "any", label: "Everything" },
  { value: "tcp", label: "TCP" },
  { value: "udp", label: "UDP" },
  { value: "both", label: "TCP and UDP" },
  { value: "icmp", label: "Ping" },
];

function AddRule() {
  const { config, edit } = useDraft();
  const nets = config?.networks ?? [];
  const empty: Rule = {
    name: "",
    action: "allow",
    from: "",
    fromIp: "",
    to: "",
    toIp: "",
    proto: "tcp",
    ports: "",
    off: false,
  };
  const [r, setR] = useState(empty);
  const set = (p: Partial<Rule>) => setR((v) => ({ ...v, ...p }));
  const ports = ["tcp", "udp", "both"].includes(r.proto);
  const badPorts = ports && !validPorts(r.ports);
  const twice = !!config?.rules.some((x) => x.name === r.name.trim());
  return (
    <form
      className="mt-4 grid items-start gap-3 sm:grid-cols-6"
      onSubmit={(e) => {
        e.preventDefault();
        edit(
          (c) =>
            void c.rules.push({
              ...r,
              name: r.name.trim(),
              fromIp: r.fromIp.trim(),
              toIp: r.to === "router" ? "" : r.toIp.trim(),
              ports: ports ? r.ports.trim() : "",
            }),
        );
        setR(empty);
      }}
    >
      <div className="sm:col-span-3">
        <TextField
          label="Name"
          value={r.name}
          onChange={(name) => set({ name })}
          maxLength={40}
          error={twice ? "Another rule has this name." : undefined}
        />
      </div>
      <div className="sm:col-span-3">
        <SelectField
          label="Decision"
          value={r.action}
          onChange={(v) => set({ action: v as Rule["action"] })}
          options={[
            { value: "allow", label: "Allow" },
            { value: "deny", label: "Deny" },
          ]}
        />
      </div>
      <div className="sm:col-span-3">
        <SelectField
          label="From"
          value={r.from}
          onChange={(from) => set({ from })}
          options={nets.map((n) => ({ value: n.id, label: n.name }))}
        />
      </div>
      <div className="sm:col-span-3">
        <TextField
          label="Only this device"
          mono
          value={r.fromIp}
          onChange={(fromIp) => set({ fromIp })}
          placeholder="All"
        />
      </div>
      <div className="sm:col-span-3">
        <SelectField
          label="To"
          value={r.to}
          onChange={(to) => set({ to })}
          options={[
            ...nets
              .filter((n) => n.id !== r.from)
              .map((n) => ({ value: n.id, label: n.name })),
            { value: "internet", label: "Internet" },
            { value: "router", label: "This router" },
          ]}
        />
      </div>
      <div className="sm:col-span-3">
        <TextField
          label="Only this address"
          mono
          value={r.to === "router" ? "" : r.toIp}
          disabled={r.to === "router"}
          onChange={(toIp) => set({ toIp })}
          placeholder="All"
        />
      </div>
      <div className="sm:col-span-3">
        <SelectField
          label="Traffic"
          value={r.proto}
          onChange={(proto) => set({ proto })}
          options={PROTOCOLS}
        />
      </div>
      <div className="sm:col-span-3">
        <TextField
          label="Ports"
          mono
          value={ports ? r.ports : ""}
          disabled={!ports}
          onChange={(v) => set({ ports: v })}
          placeholder="All"
          error={badPorts ? "Such as 80, 443, 8000-8100." : undefined}
        />
      </div>
      <div className="sm:col-span-6">
        <Button
          type="submit"
          variant="outline"
          disabled={
            !r.name.trim() ||
            twice ||
            !r.from ||
            !r.to ||
            r.from === r.to ||
            badPorts
          }
        >
          Add rule
        </Button>
      </div>
    </form>
  );
}

function Rules() {
  const { config, edit } = useDraft();
  if (!config) return null;
  const place = (id: string) =>
    id === "internet"
      ? "the internet"
      : id === "router"
        ? "this router"
        : (config.networks.find((n) => n.id === id)?.name ?? id);
  const move = (i: number, by: number) =>
    edit((c) => {
      const [r] = c.rules.splice(i, 1);
      c.rules.splice(i + by, 0, r);
    });
  return (
    <ul>
      {config.rules.map((r, i) => (
        <Row
          key={r.name}
          label={r.name}
          off={r.off}
          onToggle={(on) => edit((c) => void (c.rules[i].off = !on))}
          onRemove={() => edit((c) => void c.rules.splice(i, 1))}
          extra={
            config.rules.length > 1 ? (
              <>
                <Button
                  variant="ghost"
                  size="icon"
                  aria-label={`Move ${r.name} up`}
                  disabled={!i}
                  onClick={() => move(i, -1)}
                >
                  <ArrowUp />
                </Button>
                <Button
                  variant="ghost"
                  size="icon"
                  aria-label={`Move ${r.name} down`}
                  disabled={i === config.rules.length - 1}
                  onClick={() => move(i, 1)}
                >
                  <ArrowDown />
                </Button>
              </>
            ) : null
          }
        >
          <span className="font-medium">{r.name}</span>
          <span className="block text-muted-foreground">
            {r.action === "allow" ? "Allow" : "Deny"} {place(r.from)}
            {r.fromIp ? ` (${r.fromIp})` : ""} to {place(r.to)}
            {r.toIp ? ` (${r.toIp})` : ""}:{" "}
            {PROTOCOLS.find((p) => p.value === r.proto)?.label}
            {r.ports ? ` ${r.ports}` : ""}
          </span>
        </Row>
      ))}
    </ul>
  );
}

const KIND = {
  container: "Container",
  forward: "Forward",
  router: "Router",
  device: "Opened by a device",
};

function Exposed() {
  const { config, edit } = useDraft();
  const q = useExposure();
  if (!config) return null;
  if (q.isError)
    return <p className="text-[13px] text-destructive">{q.error.message}</p>;
  if (!q.data) return <LoadingRows rows={3} />;
  const e = q.data;
  const open = e.ports.filter((p) => p.open);
  const chosen = (p: Exposure["ports"][number]) =>
    config.containerPorts.some((o) => o.proto === p.proto && o.port === p.port);
  const containers = e.ports.filter((p) => p.kind === "container");
  const line = (p: Exposure["ports"][number]) => (
    <>
      <span className="figures inline-block w-32">
        {p.proto.toUpperCase()} {p.port}
        {p.last > p.port ? `-${p.last}` : ""}
      </span>
      <span className="text-muted-foreground">
        {KIND[p.kind]}
        {p.name ? ` · ${p.name}` : ""}
        {p.to ? ` · to ${p.to}` : ""}
        {p.source ? ` · only from ${p.source}` : ""}
        {p.idle ? " · no program answers now" : ""}
      </span>
    </>
  );
  return (
    <div className="flex flex-col gap-4 text-[13px]">
      {config.mode === "observe" ? (
        <p>
          spudrouter only watches, so these ports are as open as the host makes
          them.
        </p>
      ) : null}
      {!e.readable ? (
        <p>
          Ports published by Docker are missing here, because this container may
          not read the firewall.
        </p>
      ) : null}
      {e.shared ? (
        <p>
          {e.shared} has a private address, so another router stands in front of
          it. Nothing gets in until that router forwards ports here too.
        </p>
      ) : null}
      {open.length ? (
        <ul aria-label="Open to the internet">
          {open.map((p) => (
            <li
              key={p.kind + p.proto + p.port}
              className="flex flex-wrap items-center gap-3 border-b py-2 last:border-0"
            >
              <span className="min-w-0 flex-1">{line(p)}</span>
              {p.kind === "device" ? (
                <Button
                  variant="outline"
                  size="sm"
                  onClick={async () => {
                    try {
                      await api("POST", "ports/close", {
                        proto: p.proto,
                        port: p.port,
                      });
                    } catch (x) {
                      toast.error((x as Error).message);
                    }
                    await q.refetch();
                  }}
                >
                  Close
                </Button>
              ) : null}
            </li>
          ))}
        </ul>
      ) : (
        <p>Nothing is open to the internet.</p>
      )}
      {config.mode === "managed" ? (
        <label className="flex items-center gap-3">
          <Switch
            checked={config.closeContainers}
            onCheckedChange={(on) =>
              edit((c) => {
                c.closeContainers = on;
              })
            }
          />
          <span>
            Keep container ports closed, except those you choose
            <span className="block text-xs text-muted-foreground">
              Docker opens every published port to the internet by itself. Your
              home networks keep access.
            </span>
          </span>
        </label>
      ) : null}
      {config.closeContainers && containers.length ? (
        <ul aria-label="Container ports">
          {containers.map((p) => (
            <li
              key={p.proto + p.port}
              className="flex items-center gap-3 border-b py-2 last:border-0"
            >
              <span className="min-w-0 flex-1">{line(p)}</span>
              <Switch
                aria-label={`Open ${p.proto.toUpperCase()} ${p.port}`}
                checked={chosen(p)}
                onCheckedChange={(on) =>
                  edit((c) => {
                    c.containerPorts = c.containerPorts.filter(
                      (o) => o.proto !== p.proto || o.port !== p.port,
                    );
                    if (on)
                      c.containerPorts.push({
                        name: "Container",
                        proto: p.proto,
                        port: p.port,
                      });
                  })
                }
              />
            </li>
          ))}
        </ul>
      ) : null}
    </div>
  );
}

function AddOpen() {
  const { edit } = useDraft();
  const [f, setF] = useState({ name: "", proto: "udp", port: "" });
  const p = port(f.port);
  return (
    <form
      className="mt-4 grid items-end gap-3 sm:grid-cols-4"
      onSubmit={(e) => {
        e.preventDefault();
        edit(
          (c) =>
            void c.openPorts.push({
              name: f.name.trim(),
              proto: f.proto,
              port: p!,
            }),
        );
        setF({ name: "", proto: "udp", port: "" });
      }}
    >
      <TextField
        label="Name"
        value={f.name}
        onChange={(name) => setF({ ...f, name })}
        required
        maxLength={40}
      />
      <SelectField
        label="Protocol"
        value={f.proto}
        onChange={(proto) => setF({ ...f, proto })}
        options={PROTO}
      />
      <TextField
        label="Port"
        mono
        inputMode="numeric"
        value={f.port}
        onChange={(v) => setF({ ...f, port: v })}
      />
      <Button type="submit" variant="outline" disabled={!f.name || !p}>
        Open port
      </Button>
    </form>
  );
}

const LISTS = [
  {
    value: "https://www.spamhaus.org/drop/drop.txt",
    label: "Spamhaus DROP: networks run by criminals",
  },
  {
    value:
      "https://raw.githubusercontent.com/firehol/blocklist-ipsets/master/firehol_level1.netset",
    label: "FireHOL level 1: the worst of several lists",
  },
  {
    value: "https://cinsscore.com/list/ci-badguys.txt",
    label: "CINS Army: addresses that attack others now",
  },
];
const REGIONS = new Intl.DisplayNames(["en"], { type: "region" });
const country = (c: string) => {
  try {
    return REGIONS.of(c.toUpperCase()) ?? c.toUpperCase();
  } catch {
    return c.toUpperCase();
  }
};

function Shield() {
  const { config, live, edit } = useDraft();
  const status = useShield().data;
  const [mode, setMode] = useState<"block" | "only" | null>(null);
  const [cc, setCc] = useState("");
  if (!config) return null;
  const s = config.shield;
  const kind = mode ?? (s.only.length ? "only" : "block");
  const code = cc.trim().toLowerCase();
  const about = (source: string) => {
    const x = status?.lists.find((l) => l.source === source);
    const on = [
      ...(live?.shield.lists ?? []),
      ...(live?.shield.block ?? []),
      ...(live?.shield.only ?? []),
    ].includes(source);
    if (!on) return "Not live yet";
    if (x?.count)
      return `${x.count.toLocaleString()} ranges, loaded ${shortAge(x.at * 1000)}`;
    return x?.error ? `Not loaded: ${x.error}` : "Loading…";
  };
  const item = (source: string, label: string, remove: () => void) => (
    <li
      key={source}
      className="flex items-center gap-3 border-b py-2 text-[13px] last:border-0"
    >
      <span className="min-w-0 flex-1">
        <span className="font-medium break-all">{label}</span>
        <span className="block text-xs text-muted-foreground">
          {about(source)}
        </span>
      </span>
      <Button
        variant="ghost"
        size="icon"
        aria-label={`Remove ${label}`}
        onClick={remove}
      >
        <Trash2 />
      </Button>
    </li>
  );
  return (
    <div className="flex flex-col gap-5">
      {status && status.in + status.out > 0 ? (
        <p className="text-[13px]">
          Stopped since the last change: {status.in.toLocaleString()} from
          outside, {status.out.toLocaleString()} from your devices.
        </p>
      ) : null}
      <ul>
        {s.lists.map((u) =>
          item(u, LISTS.find((l) => l.value === u)?.label ?? u, () =>
            edit(
              (c) =>
                void (c.shield.lists = c.shield.lists.filter((x) => x !== u)),
            ),
          ),
        )}
        {s[kind].map((c1) =>
          item(
            c1,
            `${kind === "block" ? "Not from" : "Only from"} ${country(c1)}`,
            () =>
              edit(
                (c) =>
                  void (c.shield[kind] = c.shield[kind].filter(
                    (x) => x !== c1,
                  )),
              ),
          ),
        )}
      </ul>
      <div className="grid items-start gap-4 sm:grid-cols-2">
        <SelectField
          label="Add a list of attackers"
          value=""
          onChange={(v) => v && edit((c) => void c.shield.lists.push(v))}
          options={LISTS.filter((l) => !s.lists.includes(l.value))}
          hint="Nothing gets in from these addresses, and no device reaches them."
        />
        <SelectField
          label="Countries"
          value={kind}
          onChange={(v) => {
            const to = v as "block" | "only";
            setMode(to);
            edit((c) => {
              const l = [...c.shield.block, ...c.shield.only];
              c.shield = { ...c.shield, block: [], only: [], [to]: l };
            });
          }}
          options={[
            { value: "block", label: "Keep these out" },
            { value: "only", label: "Let only these in" },
          ]}
          hint="For connections from outside to your open ports. Your devices can visit any country."
        />
        <form
          className="flex items-end gap-2"
          onSubmit={(e) => {
            e.preventDefault();
            edit((c) => {
              if (!c.shield[kind].includes(code)) c.shield[kind].push(code);
            });
            setCc("");
          }}
        >
          <TextField
            label="Country code"
            mono
            value={cc}
            onChange={setCc}
            maxLength={2}
            placeholder="fj"
          />
          <Button
            type="submit"
            variant="outline"
            disabled={!/^[a-z]{2}$/.test(code)}
          >
            Add {/^[a-z]{2}$/.test(code) ? country(code) : ""}
          </Button>
        </form>
      </div>
    </div>
  );
}

export function FirewallPage() {
  const { config, edit } = useDraft();
  const devices = useDevices().data;
  if (!config)
    return (
      <Page>
        <LoadingRows />
      </Page>
    );
  return (
    <Page>
      <PageHeader
        title="Firewall"
        description="The internet side can start no connection into your networks. These are the exceptions."
      />
      <Panel
        title="Open to the internet"
        description="What strangers can reach right now."
      >
        <Exposed />
      </Panel>
      <Panel
        title="Keep out"
        description="Known attackers and whole countries. Lists are renewed every day."
      >
        <Shield />
      </Panel>
      <Panel
        title="Rules between networks"
        description="Exceptions to the access level of a network. The first rule that fits decides."
      >
        <Rules />
        <AddRule />
      </Panel>
      <Panel
        title="Port forwards"
        description="Let the internet reach one port on one of your devices."
      >
        <ul>
          {config.forwards.map((f, i) => (
            <Row
              key={f.proto + f.port + f.source}
              label={f.name}
              off={f.off}
              onToggle={(on) => edit((c) => void (c.forwards[i].off = !on))}
              onRemove={() => edit((c) => void c.forwards.splice(i, 1))}
            >
              <span className="font-medium">{f.name}</span>
              <span className="figures ml-3 text-muted-foreground">
                {f.proto === "both" ? "TCP+UDP" : f.proto.toUpperCase()}{" "}
                {f.port}
                {f.portEnd ? `-${f.portEnd}` : ""} to {f.toIp}
                {f.portEnd ? "" : `:${f.toPort}`}
                {f.source ? ` only from ${f.source}` : ""}
              </span>
            </Row>
          ))}
        </ul>
        <AddForward />
      </Panel>
      <Panel
        title="Open ports on this router"
        description="Services on the router itself that the internet may reach, such as a VPN."
      >
        <ul>
          {config.openPorts.map((o, i) => (
            <Row
              key={o.proto + o.port}
              label={o.name}
              onRemove={() => edit((c) => void c.openPorts.splice(i, 1))}
            >
              <span className="font-medium">{o.name}</span>
              <span className="figures ml-3 text-muted-foreground">
                {o.proto.toUpperCase()} {o.port}
              </span>
            </Row>
          ))}
        </ul>
        <AddOpen />
      </Panel>
      <Panel
        title="Blocked devices"
        description="They reach neither the internet nor this router. Block one from the Devices page."
      >
        {config.blocked.length ? (
          <ul>
            {config.blocked.map((id) => {
              const d = devices?.find((x) => x.id === id);
              return (
                <Row
                  key={id}
                  label={`block on ${id}`}
                  onRemove={() =>
                    edit(
                      (c) =>
                        void (c.blocked = c.blocked.filter((b) => b !== id)),
                    )
                  }
                >
                  <span className="font-medium">
                    {d ? deviceName(d) : "Unknown device"}
                  </span>
                  <span className="figures ml-3 text-muted-foreground">
                    {id.replace(/^ip:/, "")}
                  </span>
                </Row>
              );
            })}
          </ul>
        ) : (
          <p className="text-[13px] text-muted-foreground">
            No device is blocked.
          </p>
        )}
      </Panel>
    </Page>
  );
}
