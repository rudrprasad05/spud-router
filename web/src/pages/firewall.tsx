import { useState } from "react";
import { Trash2 } from "lucide-react";
import { LoadingRows, Page, PageHeader, Panel } from "@/components/kana/page";
import { SelectField, TextField } from "@/components/field";
import { Button } from "@/components/ui/button";
import { deviceName, inside, useDevices } from "@/lib/api";
import { useDraft } from "@/lib/draft";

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
}: {
  children: React.ReactNode;
  label: string;
  onRemove: () => void;
}) {
  return (
    <li className="flex items-center gap-3 border-b py-2 text-[13px] last:border-0">
      <div className="min-w-0 flex-1">{children}</div>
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
  const empty = { name: "", proto: "tcp", port: "", toIp: "", toPort: "" };
  const [f, setF] = useState(empty);
  const set = (p: Partial<typeof f>) => setF((v) => ({ ...v, ...p }));
  const from = port(f.port);
  const to = f.toPort ? port(f.toPort) : from;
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
              port: from!,
              toIp: f.toIp,
              toPort: to!,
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
      <SelectField
        label="Protocol"
        value={f.proto}
        onChange={(proto) => set({ proto })}
        options={PROTO}
      />
      <TextField
        label="Port"
        mono
        inputMode="numeric"
        value={f.port}
        onChange={(v) => set({ port: v })}
      />
      <div className="sm:col-span-2">
        <TextField
          label="To device"
          mono
          value={f.toIp}
          onChange={(toIp) => set({ toIp })}
          placeholder="192.168.2.20"
          error={badIp ? "Not in any of your networks." : undefined}
        />
      </div>
      <TextField
        label="Device port"
        mono
        inputMode="numeric"
        value={f.toPort}
        onChange={(toPort) => set({ toPort })}
        placeholder={f.port || "Same"}
      />
      <div className="flex items-end sm:col-span-5 sm:h-full sm:pb-0.5">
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
        title="Port forwards"
        description="Let the internet reach one port on one of your devices."
      >
        <ul>
          {config.forwards.map((f) => (
            <Row
              key={f.proto + f.port}
              label={f.name}
              onRemove={() =>
                edit(
                  (c) =>
                    void (c.forwards = c.forwards.filter(
                      (x) => x.proto !== f.proto || x.port !== f.port,
                    )),
                )
              }
            >
              <span className="font-medium">{f.name}</span>
              <span className="figures ml-3 text-muted-foreground">
                {f.proto.toUpperCase()} {f.port} to {f.toIp}:{f.toPort}
              </span>
            </Row>
          ))}
        </ul>
        <AddForward />
      </Panel>
      <Panel
        title="Open ports on this router"
        description="Services on the router itself that the internet may reach, such as a VPN. Containers with published ports are already reachable."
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
