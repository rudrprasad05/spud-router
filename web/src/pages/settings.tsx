import { useRef, useState } from "react";
import { Trash2 } from "lucide-react";
import { toast } from "sonner";
import { LoadingRows, Page, PageHeader, Panel } from "@/components/kana/page";
import { RelTime } from "@/components/kana/time";
import { SelectField, TextField } from "@/components/field";
import { Button } from "@/components/ui/button";
import {
  api,
  download,
  signIn,
  useRevisions,
  useStatus,
  type Config,
  inside,
  type Reservation,
} from "@/lib/api";
import { useDraft } from "@/lib/draft";

function Mode() {
  const { config, edit } = useDraft();
  const s = useStatus().data;
  if (!config || !s) return <LoadingRows rows={2} />;
  const managed = config.mode === "managed";
  const ready =
    config.networks.length > 0 &&
    Object.values(config.interfaces).includes("wan");
  return (
    <div className="flex flex-wrap items-center gap-4">
      <p className="min-w-0 flex-1 text-[13px] text-muted-foreground">
        {managed
          ? "spudrouter owns its own firewall table, VLANs and addresses. Going back to observe mode removes exactly those, and leaves the host as it was."
          : !s.canManage
            ? "This container runs without the NET_ADMIN permission, so the kernel refuses every change. To take over, start it with the managed compose file."
            : ready
              ? "Only watching. When you take over, you see every change before it is applied."
              : "Only watching. To take over, give one card the Internet role and add a network first."}
      </p>
      <Button
        variant={managed ? "outline" : "default"}
        disabled={!managed && (!s.canManage || !ready)}
        onClick={() =>
          edit((c) => void (c.mode = managed ? "observe" : "managed"))
        }
      >
        {managed ? "Return to observing" : "Take over routing"}
      </Button>
    </div>
  );
}

function Dns() {
  const { config, edit } = useDraft();
  const [upstreams, setUpstreams] = useState<string | null>(null);
  if (!config) return <LoadingRows rows={2} />;
  return (
    <div className="grid items-start gap-4 sm:grid-cols-2">
      <SelectField
        label="DNS is answered by"
        value={config.dns.mode}
        onChange={(v) =>
          edit((c) => void (c.dns.mode = v as Config["dns"]["mode"]))
        }
        options={[
          { value: "builtin", label: "Built-in" },
          { value: "external", label: "Another server" },
        ]}
        hint={
          config.dns.mode === "external"
            ? "Technitium, Pi-hole or AdGuard on this router or network."
            : "Also answers for the names of your own devices."
        }
      />
      <TextField
        label="Local domain"
        mono
        value={config.domain}
        onChange={(v) => edit((c) => void (c.domain = v))}
      />
      {config.dns.mode === "builtin" ? (
        <TextField
          label="Upstream DNS servers"
          mono
          value={upstreams ?? config.dns.upstreams.join(", ")}
          onChange={(v) => {
            setUpstreams(v);
            edit(
              (c) => void (c.dns.upstreams = v.split(/[\s,]+/).filter(Boolean)),
            );
          }}
          onBlur={() => setUpstreams(null)}
          hint="Separate several with commas."
        />
      ) : null}
    </div>
  );
}

function Names() {
  const { config, edit } = useDraft();
  const [r, setR] = useState({ name: "", ip: "" });
  const [z, setZ] = useState({ domain: "", server: "" });
  if (!config) return <LoadingRows rows={2} />;
  if (config.dns.mode !== "builtin")
    return (
      <p className="text-[13px] text-muted-foreground">
        Another server answers DNS, so its own settings decide about names.
      </p>
    );
  const row = (key: string, a: string, b: string, remove: () => void) => (
    <li
      key={key}
      className="flex items-center gap-3 border-b py-2 text-[13px] last:border-0"
    >
      <span className="figures min-w-0 flex-1 break-all">
        {a} <span className="text-muted-foreground">{b}</span>
      </span>
      <Button
        variant="ghost"
        size="icon"
        aria-label={`Remove ${a}`}
        onClick={remove}
      >
        <Trash2 />
      </Button>
    </li>
  );
  return (
    <div className="flex flex-col gap-5">
      <div>
        <ul>
          {config.dns.records.map((x, i) =>
            row(x.name + x.ip, x.name, `is ${x.ip}`, () =>
              edit((c) => void c.dns.records.splice(i, 1)),
            ),
          )}
        </ul>
        <form
          className="mt-3 grid items-end gap-3 sm:grid-cols-3"
          onSubmit={(e) => {
            e.preventDefault();
            edit((c) => void c.dns.records.push(r));
            setR({ name: "", ip: "" });
          }}
        >
          <TextField
            label="Name"
            mono
            value={r.name}
            onChange={(name) => setR({ ...r, name })}
            placeholder={`*.apps.${config.domain}`}
          />
          <TextField
            label="Address"
            mono
            value={r.ip}
            onChange={(ip) => setR({ ...r, ip })}
            placeholder="192.168.1.20"
          />
          <Button
            type="submit"
            variant="outline"
            className="justify-self-start"
            disabled={!r.name || !r.ip}
          >
            Add name
          </Button>
        </form>
      </div>
      <div>
        <ul>
          {config.dns.zones.map((x, i) =>
            row(x.domain, x.domain, `is answered by ${x.server}`, () =>
              edit((c) => void c.dns.zones.splice(i, 1)),
            ),
          )}
        </ul>
        <form
          className="mt-3 grid items-end gap-3 sm:grid-cols-3"
          onSubmit={(e) => {
            e.preventDefault();
            edit((c) => void c.dns.zones.push(z));
            setZ({ domain: "", server: "" });
          }}
        >
          <TextField
            label="Domain with its own server"
            mono
            value={z.domain}
            onChange={(domain) => setZ({ ...z, domain })}
            placeholder="corp.example"
          />
          <TextField
            label="DNS server"
            mono
            value={z.server}
            onChange={(server) => setZ({ ...z, server })}
          />
          <Button
            type="submit"
            variant="outline"
            className="justify-self-start"
            disabled={!z.domain || !z.server}
          >
            Add domain
          </Button>
        </form>
      </div>
    </div>
  );
}

const ZONES = Intl.supportedValuesOf("timeZone");

function Zone() {
  const { config, edit } = useDraft();
  if (!config) return <LoadingRows rows={1} />;
  const here = Intl.DateTimeFormat().resolvedOptions().timeZone;
  return (
    <div className="grid items-end gap-4 sm:grid-cols-2">
      <SelectField
        label="Time zone"
        value={config.timezone || "UTC"}
        onChange={(v) => edit((c) => void (c.timezone = v))}
        options={[...new Set(["UTC", here, ...ZONES])].map((z) => ({
          value: z,
          label: z,
        }))}
      />
      {(config.timezone || "UTC") !== here ? (
        <Button
          variant="outline"
          className="justify-self-start"
          onClick={() => edit((c) => void (c.timezone = here))}
        >
          Use {here}
        </Button>
      ) : null}
    </div>
  );
}

function Backup() {
  const { live, edit } = useDraft();
  const file = useRef<HTMLInputElement>(null);
  const restore = async (f: File) => {
    try {
      const c = await api<Config>(
        "POST",
        "restore",
        JSON.parse(await f.text()),
      );
      edit((d) => void Object.assign(d, c, { revision: live?.revision }));
      toast.info("The backup is in your draft. Review it to make it live.");
    } catch (e) {
      toast.error(
        e instanceof SyntaxError
          ? "This is not a spudrouter backup."
          : (e as Error).message,
      );
    }
  };
  return (
    <div className="flex flex-wrap gap-2">
      <Button
        variant="outline"
        onClick={() =>
          download(
            "backup",
            `spudrouter-${new Date().toISOString().slice(0, 10)}.json`,
          ).catch((e) => toast.error((e as Error).message))
        }
      >
        Download backup
      </Button>
      <Button variant="outline" onClick={() => file.current?.click()}>
        Restore from file
      </Button>
      <input
        ref={file}
        type="file"
        accept="application/json,.json"
        className="hidden"
        aria-label="Backup file"
        onChange={(e) => {
          const f = e.target.files?.[0];
          e.target.value = "";
          if (f) void restore(f);
        }}
      />
    </div>
  );
}

function Import() {
  const { config, edit } = useDraft();
  const [address, setAddress] = useState("");
  const [token, setToken] = useState("");
  const [leases, setLeases] = useState("no");
  const [busy, setBusy] = useState(false);
  const run = async () => {
    setBusy(true);
    try {
      const all = await api<Reservation[]>("POST", "import/technitium", {
        address,
        token,
        leases: leases === "yes",
      });
      const nets = config?.networks ?? [];
      let added = 0;
      const fits = all.filter(
        (r) =>
          nets.some((n) => inside(n.address, r.ip)) &&
          !nets.some((n) => n.address.split("/")[0] === r.ip) &&
          !config?.reservations.some((o) => o.mac === r.mac || o.ip === r.ip),
      );
      edit((c) => {
        for (const r of fits) {
          const used = c.reservations.some(
            (o) => o.name && o.name.toLowerCase() === r.name.toLowerCase(),
          );
          c.reservations.push(used ? { ...r, name: "" } : r);
        }
      });
      added = fits.length;
      toast.info(
        `${added} of ${all.length} addresses are in your draft.` +
          (added < all.length
            ? " The rest are reserved already or not in your networks."
            : ""),
      );
      setToken("");
    } catch (e) {
      toast.error((e as Error).message);
    }
    setBusy(false);
  };
  return (
    <form
      className="grid items-start gap-4 sm:grid-cols-2"
      onSubmit={(e) => {
        e.preventDefault();
        void run();
      }}
    >
      <TextField
        label="Technitium address"
        mono
        value={address}
        onChange={setAddress}
        placeholder="192.168.1.1"
      />
      <TextField
        label="API token"
        type="password"
        autoComplete="off"
        value={token}
        onChange={setToken}
        hint="Create one in Technitium under Administration, Sessions. It is used once and not stored."
      />
      <SelectField
        label="Take over"
        value={leases}
        onChange={setLeases}
        options={[
          { value: "no", label: "Reserved addresses" },
          { value: "yes", label: "Reserved and current addresses" },
        ]}
      />
      <div className="flex items-end sm:h-full sm:pb-0.5">
        <Button
          type="submit"
          variant="outline"
          disabled={!address || !token || busy}
        >
          {busy ? "Reading…" : "Import"}
        </Button>
      </div>
    </form>
  );
}

function History() {
  const revisions = useRevisions().data;
  const { live, edit } = useDraft();
  if (!revisions) return <LoadingRows rows={2} />;
  if (!revisions.length)
    return (
      <p className="text-[13px] text-muted-foreground">
        Every change you keep is stored here.
      </p>
    );
  return (
    <ul>
      {revisions.slice(0, 20).map((r) => (
        <li
          key={r.revision}
          className="flex items-start gap-4 border-b py-2.5 text-[13px] last:border-0"
        >
          <span className="figures w-8 shrink-0 text-muted-foreground">
            {r.revision}
          </span>
          <span className="min-w-0 flex-1">
            {r.summary.join(". ") || "No visible change"}
            <br />
            <RelTime
              value={r.at * 1000}
              className="text-xs text-muted-foreground"
            />
          </span>
          {r.revision === live?.revision ? (
            <span className="text-xs text-muted-foreground">In use</span>
          ) : (
            <Button
              variant="outline"
              size="sm"
              onClick={() => {
                edit(
                  (c) =>
                    void Object.assign(c, r.config, {
                      revision: live?.revision,
                    }),
                );
                toast.info(
                  `Revision ${r.revision} is in your draft. Review it to make it live.`,
                );
              }}
            >
              Restore
            </Button>
          )}
        </li>
      ))}
    </ul>
  );
}

function Password() {
  const [current, setCurrent] = useState("");
  const [password, setPassword] = useState("");
  return (
    <form
      className="grid items-start gap-4 sm:grid-cols-2"
      onSubmit={async (e) => {
        e.preventDefault();
        try {
          await signIn("password", { current, password });
          setCurrent("");
          setPassword("");
          toast.success("Password changed. Other browsers are signed out.");
        } catch (err) {
          toast.error((err as Error).message);
        }
      }}
    >
      <TextField
        label="Current password"
        type="password"
        autoComplete="current-password"
        value={current}
        onChange={setCurrent}
      />
      <TextField
        label="New password"
        type="password"
        autoComplete="new-password"
        value={password}
        onChange={setPassword}
        hint="At least 10 characters."
      />
      <Button
        type="submit"
        variant="outline"
        className="justify-self-start"
        disabled={!current || password.length < 10}
      >
        Change password
      </Button>
    </form>
  );
}

function Secure() {
  const s = useStatus().data;
  if (!s) return <LoadingRows rows={1} />;
  return (
    <div className="flex flex-wrap items-center gap-4">
      <p className="min-w-0 flex-1 text-[13px] text-muted-foreground">
        {s.secure
          ? "This connection is encrypted."
          : "This connection is not encrypted, so others on your network could read your password. HTTPS works at the same address and port."}{" "}
        The router signs its own certificate. To stop the browser's warning,
        install the router's authority on your device. It is only valid for
        private addresses and local names.
      </p>
      <div className="flex flex-wrap gap-2">
        {!s.secure ? (
          <Button asChild>
            <a href={`https://${location.host}${location.pathname}`}>
              Use HTTPS
            </a>
          </Button>
        ) : null}
        <Button variant="outline" asChild>
          <a href="/api/ca.crt" download>
            Download authority
          </a>
        </Button>
      </div>
    </div>
  );
}

export function SettingsPage() {
  return (
    <Page>
      <PageHeader title="Settings" />
      <Panel title="Operating mode">
        <Mode />
      </Panel>
      <Panel title="DNS">
        <Dns />
      </Panel>
      <Panel
        title="Names on your network"
        description="Your own DNS names. A name that starts with *. covers everything below it."
      >
        <Names />
      </Panel>
      <Panel
        title="Time zone"
        description="Used for schedules, daily totals and data plans."
      >
        <Zone />
      </Panel>
      <Panel
        title="Backup"
        description="The configuration and device names, without your password. A restored backup goes to your draft first."
      >
        <Backup />
      </Panel>
      <Panel
        title="Import from Technitium"
        description="Copies addresses into your reservations. Nothing changes in Technitium."
      >
        <Import />
      </Panel>
      <Panel
        title="History"
        description="Restoring puts an old configuration in your draft for review."
      >
        <History />
      </Panel>
      <Panel title="Encrypted connection">
        <Secure />
      </Panel>
      <Panel title="Password">
        <Password />
      </Panel>
    </Page>
  );
}
