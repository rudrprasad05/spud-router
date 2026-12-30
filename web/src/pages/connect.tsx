import { useState } from "react";
import { Trash2 } from "lucide-react";
import { toast } from "sonner";
import { LoadingRows, Page, PageHeader, Panel } from "@/components/kana/page";
import { RelTime } from "@/components/kana/time";
import { SelectField, TextField } from "@/components/field";
import { Button } from "@/components/ui/button";
import { Switch } from "@/components/ui/switch";
import {
  api,
  useKeys,
  useNotify,
  usePublicNames,
  type Notify,
  type PublicName,
} from "@/lib/api";
import { KINDS } from "@/pages/activity";

const failed = (e: unknown) => toast.error((e as Error).message);
type Settings = Notify["settings"];

function Alerts() {
  const q = useNotify();
  const [edited, setEdited] = useState<Settings | null>(null);
  const [busy, setBusy] = useState(false);
  if (!q.data) return <LoadingRows rows={4} />;
  const s = edited ?? q.data.settings;
  const set = (p: Partial<Settings>) => setEdited({ ...s, ...p });
  const save = async (test: boolean) => {
    setBusy(true);
    try {
      await api("PUT", "notify", s);
      setEdited(null);
      if (test) await api("POST", "notify/test");
      toast.success(test ? "Test sent. Check your phone." : "Saved");
    } catch (e) {
      failed(e);
    }
    await q.refetch();
    setBusy(false);
  };
  const text = (
    key: keyof Settings,
    label: string,
    placeholder = "",
    secret = false,
  ) => (
    <TextField
      label={label}
      mono={!secret}
      type={secret ? "password" : "text"}
      autoComplete="off"
      value={s[key] as string}
      placeholder={placeholder}
      onChange={(v) => set({ [key]: v })}
    />
  );
  return (
    <div className="flex flex-col gap-5 text-[13px]">
      {q.data.problem ? (
        <p role="alert" className="text-destructive">
          The last message was not delivered: {q.data.problem}
        </p>
      ) : null}
      <fieldset className="flex flex-wrap gap-x-6 gap-y-3">
        <legend className="mb-2 font-medium">Tell me about</legend>
        {Object.entries(KINDS).map(([kind, label]) => (
          <label key={kind} className="flex items-center gap-2">
            <Switch
              checked={s.kinds.includes(kind)}
              onCheckedChange={(on) =>
                set({
                  kinds: on
                    ? [...s.kinds, kind]
                    : s.kinds.filter((k) => k !== kind),
                })
              }
            />
            {label}
          </label>
        ))}
      </fieldset>
      <label className="flex items-center gap-2">
        <Switch
          checked={s.warnings}
          onCheckedChange={(warnings) => set({ warnings })}
        />
        Only warnings and errors
      </label>
      <div className="grid items-start gap-3 sm:grid-cols-2">
        {text("ntfy", "ntfy topic", "https://ntfy.sh/a-name-nobody-guesses")}
        {text("ntfyKey", "ntfy access token", "Optional", true)}
        {text("telegram", "Telegram bot token", "", true)}
        {text("chat", "Telegram chat number")}
        {text("smtp", "Mail server", "mail.example.org:587")}
        {text("to", "Send mail to")}
        {text("user", "Mail account")}
        {text("password", "Mail password", "", true)}
        {text("webhook", "Webhook", "https://…")}
        {text("syslog", "Log server (syslog)", "192.168.1.20")}
      </div>
      <div className="flex gap-2">
        <Button disabled={!edited || busy} onClick={() => void save(false)}>
          Save
        </Button>
        <Button
          variant="outline"
          disabled={busy || !(s.ntfy || s.telegram || s.webhook || s.smtp)}
          onClick={() => void save(true)}
        >
          Save and send a test
        </Button>
      </div>
    </div>
  );
}

const PROVIDERS = [
  { value: "duckdns", label: "DuckDNS" },
  { value: "cloudflare", label: "Cloudflare" },
  { value: "url", label: "Another, by web address" },
];

function PublicNames() {
  const q = usePublicNames();
  const [f, setF] = useState({ name: "", provider: "duckdns", secret: "" });
  if (!q.data) return <LoadingRows rows={2} />;
  const save = async (l: Partial<PublicName>[]) => {
    try {
      await api("PUT", "ddns", l);
      setF({ ...f, name: "", secret: "" });
    } catch (e) {
      failed(e);
    }
    await q.refetch();
  };
  return (
    <>
      <ul>
        {q.data.map((n) => (
          <li
            key={n.name}
            className="flex items-center gap-3 border-b py-2 text-[13px] last:border-0"
          >
            <span className="min-w-0 flex-1">
              <span className="figures">{n.name}</span>
              <span
                className={
                  n.error
                    ? "block text-destructive"
                    : "block text-muted-foreground"
                }
              >
                {n.error ? (
                  n.error
                ) : n.ip ? (
                  <>
                    Points to {n.ip}, set <RelTime value={n.at * 1000} />
                  </>
                ) : (
                  "Not set yet"
                )}
              </span>
            </span>
            <Button
              variant="ghost"
              size="icon"
              aria-label={`Remove ${n.name}`}
              onClick={() => void save(q.data.filter((x) => x !== n))}
            >
              <Trash2 />
            </Button>
          </li>
        ))}
      </ul>
      <form
        className="mt-4 grid items-start gap-3 sm:grid-cols-2"
        onSubmit={(e) => {
          e.preventDefault();
          void save([...q.data, f]);
        }}
      >
        <SelectField
          label="Service"
          value={f.provider}
          onChange={(provider) => setF({ ...f, provider })}
          options={PROVIDERS}
        />
        <TextField
          label="Name"
          mono
          value={f.name}
          onChange={(name) => setF({ ...f, name })}
          placeholder={
            f.provider === "duckdns" ? "me.duckdns.org" : "home.example.org"
          }
        />
        <TextField
          label={f.provider === "url" ? "Address to call" : "Token"}
          type={f.provider === "url" ? "text" : "password"}
          autoComplete="off"
          value={f.secret}
          onChange={(secret) => setF({ ...f, secret })}
          hint={
            f.provider === "url"
              ? "Write {ip} where the address belongs."
              : f.provider === "cloudflare"
                ? "Needs the permission Zone, DNS, Edit for this domain."
                : undefined
          }
        />
        <div className="flex items-end sm:pt-[22px]">
          <Button
            type="submit"
            variant="outline"
            disabled={!f.name || !f.secret}
          >
            Add name
          </Button>
        </div>
      </form>
    </>
  );
}

function Keys() {
  const q = useKeys();
  const [name, setName] = useState("");
  const [write, setWrite] = useState("read");
  const [fresh, setFresh] = useState("");
  if (!q.data) return <LoadingRows rows={2} />;
  return (
    <>
      {fresh ? (
        <div role="status" className="mb-4 rounded-md border p-3 text-[13px]">
          Copy this key now. It is not shown again.
          <code className="figures mt-1 block break-all select-all">
            {fresh}
          </code>
        </div>
      ) : null}
      <ul>
        {q.data.map((k) => (
          <li
            key={k.id}
            className="flex items-center gap-3 border-b py-2 text-[13px] last:border-0"
          >
            <span className="min-w-0 flex-1">
              <span className="font-medium">{k.name}</span>
              <span className="block text-muted-foreground">
                {k.write ? "Reads and changes" : "Only reads"} ·{" "}
                {k.used ? (
                  <>
                    used <RelTime value={k.used * 1000} />
                  </>
                ) : (
                  "never used"
                )}
              </span>
            </span>
            <Button
              variant="ghost"
              size="icon"
              aria-label={`Remove ${k.name}`}
              onClick={() =>
                void api("DELETE", `keys/${k.id}`).then(
                  () => q.refetch(),
                  failed,
                )
              }
            >
              <Trash2 />
            </Button>
          </li>
        ))}
      </ul>
      <form
        className="mt-4 grid items-end gap-3 sm:grid-cols-3"
        onSubmit={(e) => {
          e.preventDefault();
          api<{ key: string }>("POST", "keys", {
            name,
            write: write === "write",
          }).then((r) => {
            setFresh(r.key);
            setName("");
            void q.refetch();
          }, failed);
        }}
      >
        <TextField
          label="Used by"
          value={name}
          onChange={setName}
          maxLength={40}
          placeholder="Home Assistant"
        />
        <SelectField
          label="May"
          value={write}
          onChange={setWrite}
          options={[
            { value: "read", label: "Only read" },
            { value: "write", label: "Read and change" },
          ]}
        />
        <Button
          type="submit"
          variant="outline"
          className="justify-self-start"
          disabled={!name.trim()}
        >
          Create key
        </Button>
      </form>
    </>
  );
}

export function ConnectPage() {
  return (
    <Page>
      <PageHeader
        title="Alerts & access"
        description="These settings work at once, without a review."
      />
      <Panel
        title="Notifications"
        description="Messages for your phone or another program. Fill in only what you use."
      >
        <Alerts />
      </Panel>
      <Panel
        title="Public name"
        description="Keeps a name pointing at your house while your public address changes."
      >
        <PublicNames />
      </Panel>
      <Panel
        title="API keys"
        description="For Home Assistant, Grafana, Prometheus and your own scripts. Metrics are at /metrics."
      >
        <Keys />
      </Panel>
    </Page>
  );
}
