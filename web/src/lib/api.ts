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
  discover: boolean;
  autoPorts: boolean;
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
  /** Last port of a range, or 0. */
  portEnd: number;
  toIp: string;
  toPort: number;
  /** Empty is everybody. */
  source: string;
  off: boolean;
};
/** `to` is a network, "internet" or "router". */
export type Rule = {
  name: string;
  action: "allow" | "deny";
  from: string;
  fromIp: string;
  to: string;
  toIp: string;
  proto: string;
  ports: string;
  off: boolean;
};
export type Exposure = {
  ports: {
    proto: string;
    port: number;
    last: number;
    kind: "container" | "forward" | "router" | "device";
    to: string;
    name: string;
    open: boolean;
    source: string;
    idle: boolean;
  }[];
  readable: boolean;
  /** Name of the connection that has another router in front of it. */
  shared: string;
};
export type Pauses = { byHand: Record<string, number>; now: string[] };
export type ApiKey = {
  id: string;
  name: string;
  write: boolean;
  created: number;
  used: number;
};
export type Notify = {
  settings: {
    kinds: string[];
    warnings: boolean;
    ntfy: string;
    ntfyKey: string;
    syslog: string;
    telegram: string;
    chat: string;
    webhook: string;
    smtp: string;
    user: string;
    password: string;
    from: string;
    to: string;
  };
  problem: string;
};
export type PublicName = {
  name: string;
  provider: string;
  secret: string;
  ip: string;
  at: number;
  error: string;
};
export type Hop = { ttl: number; address: string; ms: number };
export type Peer = {
  name: string;
  key: string;
  ip: string;
  off: boolean;
  networks: string[];
};
export type Tunnel = {
  id: string;
  name: string;
  address: string;
  endpoint: string;
  key: string;
  own: string;
  dns: string;
  mtu: number;
};
export type Flow = {
  ip: string;
  to: string;
  name: string;
  proto: string;
  port: number;
  in: boolean;
  count: number;
  down: number;
  up: number;
};
export type ShieldStatus = {
  lists: { source: string; count: number; at: number; error: string }[];
  in: number;
  out: number;
};
export type VpnStatus = {
  key: string;
  tunnels: Record<string, { handshake: number; down: number; up: number }>;
  devices: {
    key: string;
    endpoint: string;
    handshake: number;
    down: number;
    up: number;
  }[];
};
export type OpenPort = { name: string; proto: string; port: number };
export type Config = {
  revision: number;
  mode: "observe" | "managed";
  domain: string;
  dns: {
    mode: "builtin" | "external";
    upstreams: string[];
    records: { name: string; ip: string }[];
    zones: { domain: string; server: string }[];
    encrypt: boolean;
    force: boolean;
    filter: {
      lists: string[];
      block: string[];
      allow: string[];
      free: string[];
    };
  };
  interfaces: Record<string, Role>;
  networks: Network[];
  reservations: Reservation[];
  forwards: Forward[];
  openPorts: OpenPort[];
  vpn: { port: number; host: string; peers: Peer[] };
  tunnels: Tunnel[];
  shield: { lists: string[]; block: string[]; only: string[] };
  rules: Rule[];
  closeContainers: boolean;
  containerPorts: OpenPort[];
  askNew: boolean;
  blocked: string[];
  wans: Wan[];
  paths: Path[];
  balance: boolean;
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
  sharesWith: string;
};
export type Path = { target: string; wan: string; only: boolean };
export type FilterStatus = {
  names: number;
  lists: { url: string; names: number; at: number; error: string }[];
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
  hasDefault: boolean;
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
    state:
      "current" | "updated" | "failed" | "held" | "waiting" | "stale" | "error";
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
  const r = await api<{ key?: string; code?: boolean }>("POST", path, body);
  if (r.code) return "code"; // the password was right, the authenticator app is asked too
  localStorage.setItem(KEY, r.key!);
  return "ok";
}

/** Saves a file that only a signed-in browser may read. */
export async function download(path: string, name: string, body?: unknown) {
  const r = await fetch(`/api/${path}`, {
    method: body === undefined ? "GET" : "POST",
    headers: { "X-Spudrouter": "1", "X-Spudrouter-Key": key() },
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  if (!r.ok)
    throw new ApiError(
      r.status,
      (await r.json().catch(() => null))?.error ??
        "The file cannot be downloaded.",
    );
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
  useQuery(
    get<{ setup: boolean; signedIn: boolean; viewer: boolean }>(
      "session",
      false,
    ),
  );
export const useSecond = () =>
  useQuery(get<{ app: boolean; viewer: boolean }>("second", false));
export const useUpdate = () =>
  useQuery(get<{ when: string; asked: boolean }>("update", 15_000));
export const useShield = () => useQuery(get<ShieldStatus>("shield", 5000));
export const useFlows = (device: string) =>
  useQuery(
    get<Flow[]>(`connections?device=${encodeURIComponent(device)}`, 5000),
  );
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
export const useFilter = () => useQuery(get<FilterStatus>("filter", 5000));
export const useVpn = () => useQuery(get<VpnStatus>("vpn", 5000));
export const usePauses = () => useQuery(get<Pauses>("pauses", 6000));
export const useExposure = () => useQuery(get<Exposure>("exposure", 15_000));
export const useKeys = () => useQuery(get<ApiKey[]>("keys", false));
export const useNotify = () => useQuery(get<Notify>("notify", false));
export const usePublicNames = () => useQuery(get<PublicName[]>("ddns", 15_000));
export const useRevisions = () =>
  useQuery(get<Revision[]>("revisions", 30_000));
export const useTraffic = (range: string) =>
  useQuery({
    queryKey: ["traffic", range],
    queryFn: () => api<Series>("GET", `traffic?range=${range}`),
    refetchInterval: range === "10m" ? 2000 : 30_000,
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
      sharesWith: "",
    })),
  ];
}
export function setLimit(c: Config, l: Limit) {
  c.limits = c.limits.filter((x) => x.target !== l.target);
  if (l.down || l.up) c.limits.push(l);
}

/** Removes a network together with everything that names it. */
export function removeNetwork(c: Config, id: string) {
  const gone = `network:${id}`;
  c.networks = c.networks.filter((n) => n.id !== id);
  c.rules = c.rules.filter((r) => r.from !== id && r.to !== id);
  c.limits = c.limits.filter((l) => l.target !== gone);
  c.paths = c.paths.filter((p) => p.target !== gone);
  for (const s of c.schedules) s.targets = s.targets.filter((t) => t !== gone);
  c.schedules = c.schedules.filter((s) => s.targets.length > 0);
  c.dns.filter.free = c.dns.filter.free.filter((t) => t !== gone);
}
/** The first address of a network that neither the router nor a listed device uses. */
export function freeAddress(address: string, used: string[]): string | null {
  const r = range(address);
  if (!r) return null;
  const taken = new Set([address.split("/")[0], ...used].map(ipToInt));
  for (let n = r.first; n <= r.last; n++) if (!taken.has(n)) return intToIp(n);
  return null;
}
/** What a WireGuard app needs, as a file or QR code. */
export function peerFile(o: {
  privateKey: string;
  ip: string;
  dns: string;
  serverKey: string;
  host: string;
  port: number;
  allowed: string[];
}) {
  const host = o.host.includes(":") ? `[${o.host}]` : o.host;
  return `[Interface]
PrivateKey = ${o.privateKey}
Address = ${o.ip}/32
${o.dns ? `DNS = ${o.dns}\n` : ""}
[Peer]
PublicKey = ${o.serverKey}
Endpoint = ${host}:${o.port}
AllowedIPs = ${o.allowed.join(", ")}
PersistentKeepalive = 25
`;
}
/** The network an address with prefix belongs to: 192.168.1.1/24 is in 192.168.1.0/24. */
export const networkOf = (address: string) => {
  const r = range(address);
  return r ? `${intToIp(r.first - 1)}/${address.split("/")[1]}` : address;
};

/** A port or range from text such as "80" or "8000-8010". */
export function portRange(s: string): [number, number] | null {
  const m = /^(\d{1,5})(?:\s*-\s*(\d{1,5}))?$/.exec(s.trim());
  if (!m) return null;
  const a = Number(m[1]);
  const b = Number(m[2] ?? m[1]);
  return a >= 1 && b <= 65535 && a <= b ? [a, b] : null;
}
export const validPorts = (s: string) =>
  s.split(",").every((p) => !p.trim() || portRange(p));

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
