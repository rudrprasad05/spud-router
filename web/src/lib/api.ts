/** The only module that talks to the router. Types mirror the Go structs. */
import { useQuery } from "@tanstack/react-query";

export type Access = "full" | "internet" | "isolated";
export type Role = "wan" | "lan" | "ignore";
export type Service = "builtin" | "external" | "off";
export type Network = {
  id: string;
  name: string;
  parent: string;
  vlan: number;
  address: string;
  access: Access;
  dhcp: {
    mode: Service;
    start: string;
    end: string;
    leaseMinutes: number;
    dns: string[];
  };
};
export type Reservation = { mac: string; ip: string; name: string };
export type Forward = {
  name: string;
  proto: string;
  port: number;
  toIp: string;
  toPort: number;
};
export type OpenPort = { name: string; proto: string; port: number };
export type Config = {
  revision: number;
  mode: "observe" | "managed";
  domain: string;
  dns: { mode: "builtin" | "external"; upstreams: string[] };
  interfaces: Record<string, Role>;
  networks: Network[];
  reservations: Reservation[];
  forwards: Forward[];
  openPorts: OpenPort[];
  blocked: string[];
  wans: Wan[];
  limits: Limit[];
  schedules: Schedule[];
  timezone: string;
  failbackMinutes: number;
};
/** Speeds are kbit/s; 0 is no limit. */
export type Wan = {
  mac: string;
  name: string;
  down: number;
  up: number;
  minDown: number;
  dataGb: number;
  resetDay: number;
  atLimit: "switch" | "stop";
};
export type Limit = { target: string; down: number; up: number };
export type Schedule = {
  name: string;
  targets: string[];
  days: number[];
  from: string;
  to: string;
};
export type WanStatus = {
  mac: string;
  name: string;
  interface: string;
  active: boolean;
  pinned: boolean;
  connected: boolean;
  internet: boolean;
  why: string;
  slow: boolean;
  down: number;
  up: number;
  testedAt: number;
  used: number;
  plan: number;
  resetsAt: number;
  over: boolean;
};
export type Bytes = { down: number; up: number };
export type Usage = {
  days: { day: string; cards: Record<string, Bytes> }[];
  devices: Record<string, Record<string, Bytes>>;
};
export type Interface = {
  index: number;
  name: string;
  mac: string;
  kind: string;
  bus: string;
  driver: string;
  up: boolean;
  speedMbps: number;
  mtu: number;
  addresses: string[];
  gateway: string;
  metric: number;
  rxBytes: number;
  txBytes: number;
  errors: number;
  suggested: Role | "";
  role: Role | "";
  master: string;
  parent: string;
};
export type Device = {
  id: string;
  mac: string;
  ips: string[];
  name: string;
  host: string;
  vendor: string;
  interface: string;
  randomized: boolean;
  repeater: boolean;
  single: boolean;
  via: string;
  firstSeen: number;
  lastSeen: number;
  known: boolean;
  online: boolean;
  up: number;
  down: number;
  upRate: number;
  downRate: number;
};
export type Plan = {
  steps: string[];
  warnings: string[];
  errors: string[];
  nft: string;
  dnsmasq: string;
};
export type Status = {
  version: string;
  uptime: number;
  now: number;
  mode: Config["mode"];
  canManage: boolean;
  forwarding: boolean;
  engine: {
    pendingDeadline: number | null;
    error: string;
    dhcpRunning: boolean;
    dnsRunning: boolean;
  };
  latency: {
    interface: string;
    target: string;
    ms: number;
    loss: number;
    at: number;
  }[];
  connections: { used: number; limit: number } | null;
  secure: boolean;
  update: {
    state: "current" | "updated" | "failed" | "held" | "stale" | "error";
    version: string;
    text: string;
    at: number;
  } | null;
};
export type Series = {
  times: number[];
  rx: Record<string, (number | null)[]>;
  tx: Record<string, (number | null)[]>;
};
export type Event = {
  at: number;
  level: "info" | "warning" | "error";
  kind: string;
  text: string;
};
export type Revision = {
  revision: number;
  at: number;
  summary: string[];
  config: Config;
};

export class ApiError extends Error {
  constructor(
    public status: number,
    message: string,
  ) {
    super(message);
  }
}

/**
 * The second half of the session. Browsers send the cookie to every program on the router's
 * address, whatever its port. This storage belongs to the panel's own port alone.
 */
const KEY = "spudrouter-key";
const key = () => localStorage.getItem(KEY) ?? "";

export async function signIn(path: string, body: unknown) {
  const r = await api<{ key: string }>("POST", path, body);
  localStorage.setItem(KEY, r.key);
}

/** Saves a file that only a signed-in browser may read. */
export async function download(path: string, name: string) {
  const r = await fetch(`/api/${path}`, {
    headers: { "X-Spudrouter-Key": key() },
  });
  if (!r.ok) throw new ApiError(r.status, "The file cannot be downloaded.");
  const a = document.createElement("a");
  a.href = URL.createObjectURL(await r.blob());
  a.download = name;
  a.click();
  URL.revokeObjectURL(a.href);
}

export async function api<T>(
  method: string,
  path: string,
  body?: unknown,
): Promise<T> {
  let r: Response;
  try {
    r = await fetch(`/api/${path}`, {
      method,
      headers: {
        "X-Spudrouter": "1",
        "X-Spudrouter-Key": key(),
        ...(body === undefined ? {} : { "Content-Type": "application/json" }),
      },
      body: body === undefined ? undefined : JSON.stringify(body),
    });
  } catch {
    throw new ApiError(0, "The router does not answer.");
  }
  const data = await r.json().catch(() => null);
  if (!r.ok)
    throw new ApiError(
      r.status,
      data?.error ?? `The router answered with an error (${r.status}).`,
    );
  return data as T;
}

const get = <T>(key: string, every: number | false) => ({
  queryKey: [key],
  queryFn: () => api<T>("GET", key),
  refetchInterval: every,
});
export const useSession = () =>
  useQuery(get<{ setup: boolean; signedIn: boolean }>("session", false));
export const useStatus = () => useQuery(get<Status>("status", 3000));
export const useInterfaces = () =>
  useQuery(get<Interface[]>("interfaces", 5000));
export const useDevices = () => useQuery(get<Device[]>("devices", 6000));
export const useConfig = () => useQuery(get<Config>("config", 10_000));
export const useEvents = () => useQuery(get<Event[]>("events", 10_000));
export const useWan = () => useQuery(get<WanStatus[]>("wan", 3000));
export const useUsage = (days: number) =>
  useQuery({
    queryKey: ["usage", days],
    queryFn: () => api<Usage>("GET", `usage?days=${days}`),
    refetchInterval: 15_000,
  });
export const useRevisions = () =>
  useQuery(get<Revision[]>("revisions", 30_000));
export const useTraffic = (range: string) =>
  useQuery({
    queryKey: ["traffic", range],
    queryFn: () => api<Series>("GET", `traffic?range=${range}`),
    refetchInterval: range === "24h" ? 30_000 : 2000,
  });

/** Cards a person can plug in. VLAN links share their card's hardware address, so leave them out. */
export const isCard = (i: Interface) =>
  !i.master && ["ethernet", "wifi", "bond", "bridge"].includes(i.kind);

/** Internet cards in priority order, like the router's own list. */
export function wanOrder(c: Config): Wan[] {
  const is = (mac: string) => c.interfaces[mac] === "wan";
  const listed = c.wans.filter((w) => is(w.mac));
  const rest = Object.keys(c.interfaces)
    .filter((m) => is(m) && !listed.some((w) => w.mac === m))
    .sort();
  return [
    ...listed,
    ...rest.map((mac): Wan => ({
      mac,
      name: "",
      down: 0,
      up: 0,
      minDown: 0,
      dataGb: 0,
      resetDay: 1,
      atLimit: "switch",
    })),
  ];
}
export function setLimit(c: Config, l: Limit) {
  c.limits = c.limits.filter((x) => x.target !== l.target);
  if (l.down || l.up) c.limits.push(l);
}

export const deviceName = (d: Device) =>
  d.name ||
  d.host ||
  (d.repeater ? "Wi-Fi repeater" : d.via ? "Behind repeater" : d.vendor) ||
  "Unknown device";
/** Network prefix helpers for /16 to /30 IPv4 addresses with a prefix, such as 192.168.1.1/24. */
export const ipToInt = (ip: string) =>
  ip.split(".").reduce((n, p) => n * 256 + Number(p), 0);
export const intToIp = (n: number) =>
  [24, 16, 8, 0].map((s) => Math.floor(n / 2 ** s) % 256).join(".");
export function range(address: string): { first: number; last: number } | null {
  const m = /^(\d{1,3}(?:\.\d{1,3}){3})\/(\d{1,2})$/.exec(address.trim());
  if (!m || Number(m[2]) < 16 || Number(m[2]) > 30) return null;
  const size = 2 ** (32 - Number(m[2]));
  const base = Math.floor(ipToInt(m[1]) / size) * size;
  return { first: base + 1, last: base + size - 2 };
}
export const inside = (address: string, ip: string) => {
  const r = range(address);
  const n = ipToInt(ip);
  return !!r && n >= r.first && n <= r.last;
};
