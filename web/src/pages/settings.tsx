import { useRef, useState } from "react";
import { toast } from "sonner";
import { renderSVG } from "uqr";
import changelog from "../../../CHANGELOG.md?raw";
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
  useSecond,
  useSession,
  useUpdate,
} from "@/lib/api";
import { useDraft } from "@/lib/draft";
import { findReservations } from "@/lib/import";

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
      <p className="min-w-0 flex-1 basis-64 text-[13px] text-muted-foreground">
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
  const merge = (all: Reservation[]) => {
    const nets = config?.networks ?? [];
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
    const added = fits.length;
    toast.info(
      `${added} of ${all.length} addresses are in your draft.` +
        (added < all.length
          ? " The rest are reserved already or not in your networks."
          : ""),
    );
  };
  const run = async () => {
    setBusy(true);
    try {
      merge(
        await api<Reservation[]>("POST", "import/technitium", {
          address,
          token,
          leases: leases === "yes",
        }),
      );
      setToken("");
    } catch (e) {
      toast.error((e as Error).message);
    }
    setBusy(false);
  };
  return (
    <div className="flex flex-col gap-5">
      <label className="flex flex-col gap-1.5 text-[13px]">
        <span className="font-medium">Settings file of another router</span>
        <input
          type="file"
          className="text-xs file:mr-3 file:rounded-md file:border file:bg-card file:px-3 file:py-2 file:text-foreground"
          onChange={async (e) => {
            const f = e.target.files?.[0];
            e.target.value = "";
            if (!f) return;
            const all = findReservations(await f.text());
            if (all.length) merge(all);
            else toast.error("No reserved address was found in this file.");
          }}
        />
        <span className="text-xs text-muted-foreground">
          Read here in your browser. It is not sent anywhere.
        </span>
      </label>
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
    </div>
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

/** Asks for a code when an authenticator app protects the account. */
function Code({
  value,
  onChange,
}: {
  value: string;
  onChange: (v: string) => void;
}) {
  return (
    <TextField
      label="Code from your authenticator app"
      mono
      inputMode="numeric"
      autoComplete="one-time-code"
      value={value}
      onChange={onChange}
    />
  );
}

function Second() {
  const q = useSecond();
  const [fresh, setFresh] = useState<{ secret: string; link: string } | null>(
    null,
  );
  const [code, setCode] = useState("");
  const [password, setPassword] = useState("");
  const send = async (body: object, ok: string) => {
    try {
      await api("POST", "second", body);
      setFresh(null);
      setCode("");
      setPassword("");
      toast.success(ok);
    } catch (e) {
      toast.error((e as Error).message);
    }
    await q.refetch();
  };
  if (!q.data) return <LoadingRows rows={1} />;
  if (q.data.app)
    return (
      <form
        className="grid items-end gap-4 sm:grid-cols-3"
        onSubmit={(e) => {
          e.preventDefault();
          void send({ off: true, password, code }, "Switched off");
        }}
      >
        <TextField
          label="Password"
          type="password"
          autoComplete="current-password"
          value={password}
          onChange={setPassword}
        />
        <Code value={code} onChange={setCode} />
        <Button
          type="submit"
          variant="outline"
          className="justify-self-start"
          disabled={!password || !code}
        >
          Switch off
        </Button>
      </form>
    );
  if (!fresh)
    return (
      <Button
        variant="outline"
        onClick={async () => {
          try {
            setFresh(await api("POST", "second/new"));
          } catch (e) {
            toast.error((e as Error).message);
          }
        }}
      >
        Set up an authenticator app
      </Button>
    );
  return (
    <form
      className="flex flex-wrap items-start gap-6"
      onSubmit={(e) => {
        e.preventDefault();
        void send({ secret: fresh.secret, code }, "Switched on");
      }}
    >
      <div
        role="img"
        aria-label="QR code for the authenticator app"
        className="size-48 overflow-hidden rounded-md border bg-white p-2 [&_svg]:size-full"
        dangerouslySetInnerHTML={{
          __html: renderSVG(fresh.link, { border: 2 }),
        }}
      />
      <div className="flex min-w-0 flex-1 flex-col items-start gap-4 text-[13px]">
        <p>
          Scan this with an app such as Aegis, 2FAS or Google Authenticator, or
          enter <span className="figures break-all">{fresh.secret}</span>. Then
          enter the code it shows.
        </p>
        <Code value={code} onChange={setCode} />
        <Button type="submit" disabled={!code}>
          Switch on
        </Button>
      </div>
    </form>
  );
}

function Viewer() {
  const q = useSecond();
  const [password, setPassword] = useState("");
  const send = async (pw: string, ok: string) => {
    try {
      await api("POST", "viewer", { password: pw });
      setPassword("");
      toast.success(ok);
    } catch (e) {
      toast.error((e as Error).message);
    }
    await q.refetch();
  };
  if (!q.data) return <LoadingRows rows={1} />;
  return (
    <form
      className="flex flex-wrap items-end gap-3"
      onSubmit={(e) => {
        e.preventDefault();
        void send(password, "Password for looking set");
      }}
    >
      <TextField
        label={
          q.data.viewer ? "New password for looking" : "Password for looking"
        }
        type="password"
        autoComplete="new-password"
        value={password}
        onChange={setPassword}
        hint="At least 10 characters, and not your own."
      />
      <div className="flex gap-2 pb-[22px]">
        <Button type="submit" variant="outline" disabled={password.length < 10}>
          {q.data.viewer ? "Change" : "Set"}
        </Button>
        {q.data.viewer ? (
          <Button
            type="button"
            variant="outline"
            onClick={() => send("", "Removed")}
          >
            Remove
          </Button>
        ) : null}
      </div>
    </form>
  );
}

function Updates() {
  const q = useUpdate();
  const s = useStatus().data;
  const [all, setAll] = useState(false);
  if (!q.data || !s) return <LoadingRows rows={2} />;
  const send = async (body: object, ok: string) => {
    try {
      await api("POST", "update", body);
      toast.success(ok);
    } catch (e) {
      toast.error((e as Error).message);
    }
    await q.refetch();
  };
  const waiting = s.update?.state === "waiting";
  const notes = changelog
    .split(/^## /m)
    .slice(1)
    .map((t) => ({ version: t.slice(0, t.indexOf("\n")).trim(), text: t }));
  return (
    <div className="flex flex-col gap-5">
      <div className="grid items-start gap-4 sm:grid-cols-2">
        <SelectField
          label="Install updates"
          value={q.data.when}
          onChange={(when) => send({ when }, "Saved")}
          options={[
            { value: "any", label: "At any time" },
            ...Array.from({ length: 24 }, (_, h) => ({
              value: String(h),
              label: `Between ${h}:00 and ${(h + 2) % 24}:00`,
            })),
            { value: "manual", label: "Only when I ask" },
          ]}
          hint="An update interrupts DHCP and DNS for a few seconds. Routing goes on. The clock is that of the machine."
        />
        <div className="flex flex-col items-start gap-2 text-[13px] sm:pt-[22px]">
          <span>
            {waiting
              ? `${s.update?.version} is ready.`
              : `Running ${s.version}.`}
          </span>
          {waiting ? (
            <Button
              disabled={q.data.asked}
              onClick={() =>
                send({ now: true }, "It is installed within the hour")
              }
            >
              {q.data.asked ? "Installed within the hour" : "Install"}
            </Button>
          ) : null}
        </div>
      </div>
      <div className="flex flex-col gap-4 text-[13px]">
        {notes.slice(0, all ? undefined : 1).map((n) => (
          <section key={n.version}>
            <h3 className="font-medium">{n.version}</h3>
            <div className="mt-1 text-muted-foreground">
              {n.text
                .split("\n")
                .slice(1)
                .filter((l) => l.trim())
                .map((l, i) => (
                  <p key={i} className={l.startsWith("- ") ? "pl-3" : ""}>
                    {l.replace(/^### /, "").replace(/\*\*|`/g, "")}
                  </p>
                ))}
            </div>
          </section>
        ))}
        {!all ? (
          <Button
            variant="ghost"
            size="sm"
            className="self-start"
            onClick={() => setAll(true)}
          >
            Earlier versions
          </Button>
        ) : null}
      </div>
    </div>
  );
}

function Password() {
  const app = useSecond().data?.app;
  const [code, setCode] = useState("");
  const [current, setCurrent] = useState("");
  const [password, setPassword] = useState("");
  return (
    <form
      className="grid items-start gap-4 sm:grid-cols-2"
      onSubmit={async (e) => {
        e.preventDefault();
        try {
          await signIn("password", { current, password, code });
          setCode("");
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
      {app ? <Code value={code} onChange={setCode} /> : null}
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
      <p className="min-w-0 flex-1 basis-64 text-[13px] text-muted-foreground">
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
  const viewer = useSession().data?.viewer;
  return (
    <Page>
      <PageHeader title="Settings" />
      {!viewer ? (
        <Panel title="Updates">
          <Updates />
        </Panel>
      ) : null}
      <Panel title="Operating mode">
        <Mode />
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
        title="Import reserved addresses"
        description="From Technitium, or from a settings file of Pi-hole, OpenWrt, OPNsense, pfSense, MikroTik, Kea or a table. Nothing changes there."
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
      {!viewer ? (
        <>
          <Panel title="Password">
            <Password />
          </Panel>
          <Panel
            title="Authenticator app"
            description="Signing in then needs your password and a code from your phone. If you lose the phone, reset the password on the machine."
          >
            <Second />
          </Panel>
          <Panel
            title="Look, but not touch"
            description="A second password for people who may look at the panel and change nothing. They do not see secrets or what a device connects to."
          >
            <Viewer />
          </Panel>
        </>
      ) : null}
    </Page>
  );
}
