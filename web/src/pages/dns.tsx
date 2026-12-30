import { useState } from "react";
import { Trash2 } from "lucide-react";
import { LoadingRows, Page, PageHeader, Panel } from "@/components/kana/page";
import { SelectField, SwitchField, TextField } from "@/components/field";
import { Button } from "@/components/ui/button";
import { useFilter, type Config } from "@/lib/api";
import { useDraft } from "@/lib/draft";
import { shortAge } from "@/lib/format";
import { useTargets } from "@/pages/limits";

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
      {config.dns.mode === "builtin" ? (
        <SwitchField
          label="Encrypt questions to the internet"
          hint="Your provider cannot read or change them (DNS over TLS). 1.1.1.1, 8.8.8.8 and 9.9.9.9 support it."
          checked={config.dns.encrypt}
          onChange={(on) => edit((c) => void (c.dns.encrypt = on))}
        />
      ) : null}
      <SwitchField
        label="Answer questions to other DNS servers here"
        hint="Some TVs and apps ask 8.8.8.8 to get around your settings. DNS servers at home stay reachable."
        checked={config.dns.force}
        onChange={(on) => edit((c) => void (c.dns.force = on))}
      />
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

const LISTS = [
  {
    value: "https://small.oisd.nl/domainswild2",
    label: "OISD small: ads and tracking, breaks little",
  },
  {
    value: "https://big.oisd.nl/domainswild2",
    label: "OISD big: more, needs more memory",
  },
  {
    value: "https://raw.githubusercontent.com/StevenBlack/hosts/master/hosts",
    label: "StevenBlack: ads and malware",
  },
  {
    value: "https://urlhaus-filter.pages.dev/urlhaus-filter-hosts.txt",
    label: "URLhaus: malware only",
  },
];

function Owned({ kind }: { kind: "block" | "allow" }) {
  const { config, edit } = useDraft();
  const [v, setV] = useState("");
  if (!config) return null;
  return (
    <div>
      <form
        className="flex items-end gap-2"
        onSubmit={(e) => {
          e.preventDefault();
          edit((c) => {
            const l = c.dns.filter[kind];
            const n = v.trim().toLowerCase();
            if (!l.includes(n)) l.push(n);
          });
          setV("");
        }}
      >
        <TextField
          label={kind === "block" ? "Always block" : "Never block"}
          mono
          value={v}
          onChange={setV}
          placeholder="example.com"
        />
        <Button type="submit" variant="outline" disabled={!v.trim()}>
          Add
        </Button>
      </form>
      <ul className="mt-2">
        {config.dns.filter[kind].map((n) => (
          <li key={n} className="flex items-center gap-2 text-[13px]">
            <span className="figures min-w-0 flex-1 break-all">{n}</span>
            <Button
              variant="ghost"
              size="icon"
              aria-label={`Remove ${n}`}
              onClick={() =>
                edit(
                  (c) =>
                    void (c.dns.filter[kind] = c.dns.filter[kind].filter(
                      (x) => x !== n,
                    )),
                )
              }
            >
              <Trash2 />
            </Button>
          </li>
        ))}
      </ul>
    </div>
  );
}

function Free() {
  const { config, edit } = useDraft();
  const { name, options } = useTargets(config);
  if (!config) return null;
  const free = config.dns.filter.free;
  const set = (l: string[]) => edit((c) => void (c.dns.filter.free = l));
  return (
    <div className="grid items-start gap-4 sm:grid-cols-2">
      <SelectField
        label="Block nothing for"
        value=""
        onChange={(v) => v && set([...free, v])}
        options={options.filter((o) => !free.includes(o.value))}
        hint="A device or network that needs every name, such as a work computer."
      />
      <ul className="text-[13px] sm:pt-[22px]">
        {free.map((t) => (
          <li key={t} className="flex items-center gap-3">
            <span className="min-w-0 flex-1">{name(t)}</span>
            <Button
              variant="ghost"
              size="icon"
              aria-label={`Block for ${name(t)} again`}
              onClick={() => set(free.filter((x) => x !== t))}
            >
              <Trash2 />
            </Button>
          </li>
        ))}
      </ul>
    </div>
  );
}

function Blocking() {
  const { config, live, edit } = useDraft();
  const status = useFilter().data;
  const [url, setUrl] = useState("");
  if (!config) return <LoadingRows rows={2} />;
  if (config.dns.mode !== "builtin")
    return (
      <p className="text-[13px] text-muted-foreground">
        Another server answers DNS, so it decides what is blocked.
      </p>
    );
  const lists = config.dns.filter.lists;
  const add = (u: string) =>
    edit((c) => {
      if (!c.dns.filter.lists.includes(u)) c.dns.filter.lists.push(u);
    });
  return (
    <div className="flex flex-col gap-5">
      <ul>
        {lists.map((u) => {
          const s = status?.lists.find((x) => x.url === u);
          return (
            <li
              key={u}
              className="flex items-center gap-3 border-b py-2 text-[13px] last:border-0"
            >
              <span className="min-w-0 flex-1">
                <span className="font-medium">
                  {LISTS.find((l) => l.value === u)?.label ?? u}
                </span>
                <span className="figures block text-xs text-muted-foreground">
                  {!live?.dns.filter.lists.includes(u)
                    ? "Not live yet"
                    : s?.names
                      ? `${s.names.toLocaleString()} names, loaded ${shortAge(s.at * 1000)}`
                      : s?.error
                        ? ""
                        : "Loading…"}
                </span>
                {s?.error ? (
                  <span className="block text-xs text-destructive">
                    Not loaded: {s.error}
                  </span>
                ) : null}
              </span>
              <Button
                variant="ghost"
                size="icon"
                aria-label={`Remove ${u}`}
                onClick={() =>
                  edit(
                    (c) =>
                      void (c.dns.filter.lists = c.dns.filter.lists.filter(
                        (x) => x !== u,
                      )),
                  )
                }
              >
                <Trash2 />
              </Button>
            </li>
          );
        })}
      </ul>
      <div className="grid items-start gap-4 sm:grid-cols-2">
        <SelectField
          label="Add a list"
          value=""
          onChange={(v) => v && add(v)}
          options={LISTS.filter((l) => !lists.includes(l.value))}
        />
        <form
          className="flex items-end gap-2"
          onSubmit={(e) => {
            e.preventDefault();
            add(url.trim());
            setUrl("");
          }}
        >
          <TextField
            label="Or its web address"
            mono
            value={url}
            onChange={setUrl}
            placeholder="https://"
          />
          <Button
            type="submit"
            variant="outline"
            disabled={!/^https?:\/\/./.test(url.trim())}
          >
            Add
          </Button>
        </form>
        <Owned kind="block" />
        <Owned kind="allow" />
      </div>
      <Free />
    </div>
  );
}

export function DnsPage() {
  const status = useFilter().data;
  return (
    <Page>
      <PageHeader
        title="DNS"
        description="Turns names into addresses for every device, and can refuse the ones you do not want."
      />
      <Panel title="Server">
        <Dns />
      </Panel>
      <Panel
        title="Blocking"
        description={
          status?.names
            ? `${status.names.toLocaleString()} names get no answer. Lists are renewed every day.`
            : "Names of advertising, tracking and malware get no answer, on every device."
        }
      >
        <Blocking />
      </Panel>
      <Panel
        title="Names on your network"
        description="Your own DNS names. A name that starts with *. covers everything below it."
      >
        <Names />
      </Panel>
    </Page>
  );
}
