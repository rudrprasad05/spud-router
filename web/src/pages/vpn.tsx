import { useState } from "react";
import { KeyRound, Trash2 } from "lucide-react";
import { toast } from "sonner";
import { renderSVG } from "uqr";
import {
  EmptyState,
  LoadingRows,
  Page,
  PageHeader,
  Panel,
} from "@/components/kana/page";
import { StatusBadge } from "@/components/kana/status";
import { SelectField, TextField } from "@/components/field";
import { Button } from "@/components/ui/button";
import { Switch } from "@/components/ui/switch";
import {
  api,
  freeAddress,
  networkOf,
  peerFile,
  removeNetwork,
  usePublicNames,
  useVpn,
  type Access,
  type Network,
  type Peer,
  type VpnStatus,
} from "@/lib/api";
import { useDraft } from "@/lib/draft";
import { formatBytes, shortAge } from "@/lib/format";
import { ACCESS } from "@/pages/networks";

function New({
  file,
  name,
  onDone,
}: {
  file: string;
  name: string;
  onDone: () => void;
}) {
  const { dirty } = useDraft();
  const save = () => {
    const a = document.createElement("a");
    a.href = URL.createObjectURL(new Blob([file], { type: "text/plain" }));
    // WireGuard takes the tunnel's name from the file, and allows few characters.
    a.download = `${name.replace(/[^a-zA-Z0-9]+/g, "-").slice(0, 15)}.conf`;
    a.click();
    URL.revokeObjectURL(a.href);
  };
  return (
    <Panel
      title={`Connect ${name}`}
      description="Scan this with the WireGuard app. The router does not keep the device's key, so it cannot be shown again."
    >
      <div className="flex flex-wrap items-start gap-6">
        <div
          role="img"
          aria-label={`QR code for ${name}`}
          className="size-64 overflow-hidden rounded-md border bg-white p-2 [&_svg]:size-full"
          dangerouslySetInnerHTML={{ __html: renderSVG(file, { border: 2 }) }}
        />
        <div className="flex min-w-0 flex-1 flex-col items-start gap-3 text-[13px]">
          <p>
            On a computer, download the file and import it in WireGuard. Whoever
            has the code or the file can connect as this device.
          </p>
          {dirty ? (
            <p className="text-warning">
              The device can connect after you review and apply your changes.
            </p>
          ) : null}
          <div className="flex flex-wrap gap-2">
            <Button variant="outline" onClick={save}>
              Download file
            </Button>
            <Button onClick={onDone}>Done</Button>
          </div>
        </div>
      </div>
    </Panel>
  );
}

function Peers({ net, status }: { net: Network; status?: VpnStatus }) {
  const { config, live, edit } = useDraft();
  const [name, setName] = useState("");
  const [route, setRoute] = useState("home");
  const [fresh, setFresh] = useState<{ file: string; name: string } | null>(
    null,
  );
  if (!config) return null;
  const vpn = config.vpn;
  const twice = vpn.peers.some((p) => p.name === name.trim());
  const add = async () => {
    const ip = freeAddress(
      net.address,
      vpn.peers.map((p) => p.ip),
    );
    if (!ip || !status) return void toast.error("No address is left.");
    try {
      const k = await api<{ private: string; public: string }>(
        "POST",
        "vpn/keys",
      );
      edit(
        (c) =>
          void c.vpn.peers.push({
            name: name.trim(),
            key: k.public,
            ip,
            off: false,
          }),
      );
      setFresh({
        name: name.trim(),
        file: peerFile({
          privateKey: k.private,
          ip,
          dns: net.address.split("/")[0],
          serverKey: status.key,
          host: vpn.host,
          port: vpn.port,
          allowed:
            route === "all"
              ? ["0.0.0.0/0", "::/0"]
              : config.networks.map((n) => networkOf(n.address)),
        }),
      });
      setName("");
    } catch (e) {
      toast.error((e as Error).message);
    }
  };
  const state = (p: Peer) => {
    const s = status?.devices.find((d) => d.key === p.key);
    if (p.off) return { tone: "muted" as const, label: "Off" };
    if (!live?.vpn.peers.some((x) => x.key === p.key))
      return { tone: "warning" as const, label: "Not live yet" };
    if (!s?.handshake) return { tone: "muted" as const, label: "Never seen" };
    return Date.now() / 1000 - s.handshake < 180
      ? { tone: "success" as const, label: "Connected" }
      : {
          tone: "muted" as const,
          label: `Away · ${shortAge(s.handshake * 1000)}`,
        };
  };
  return (
    <>
      {fresh ? <New {...fresh} onDone={() => setFresh(null)} /> : null}
      <Panel title="Devices">
        <ul>
          {vpn.peers.map((p, i) => {
            const s = status?.devices.find((d) => d.key === p.key);
            return (
              <li
                key={p.key}
                className="flex flex-wrap items-center gap-3 border-b py-2.5 text-[13px] last:border-0"
              >
                <span className="min-w-0 flex-1">
                  <span className="font-medium">{p.name}</span>
                  <span className="figures block text-xs text-muted-foreground">
                    {p.ip}
                    {s && s.down + s.up > 0
                      ? ` · ${formatBytes(s.down)} down, ${formatBytes(s.up)} up`
                      : ""}
                  </span>
                </span>
                <StatusBadge status={state(p)} />
                <Switch
                  aria-label={`Allow ${p.name}`}
                  checked={!p.off}
                  onCheckedChange={(on) =>
                    edit((c) => void (c.vpn.peers[i].off = !on))
                  }
                />
                <Button
                  variant="ghost"
                  size="icon"
                  aria-label={`Remove ${p.name}`}
                  onClick={() => edit((c) => void c.vpn.peers.splice(i, 1))}
                >
                  <Trash2 />
                </Button>
              </li>
            );
          })}
        </ul>
        <form
          className="mt-4 grid items-start gap-3 sm:grid-cols-3"
          onSubmit={(e) => {
            e.preventDefault();
            void add();
          }}
        >
          <TextField
            label="Name"
            value={name}
            onChange={setName}
            maxLength={40}
            placeholder="My phone"
            error={twice ? "Another device has this name." : undefined}
          />
          <SelectField
            label="Send through the VPN"
            value={route}
            onChange={setRoute}
            options={[
              { value: "home", label: "Only traffic for home" },
              { value: "all", label: "Everything" },
            ]}
            hint={
              route === "all"
                ? "Safer on public Wi-Fi. Uses your home connection for everything."
                : undefined
            }
          />
          <div className="flex items-end sm:pt-[22px]">
            <Button
              type="submit"
              variant="outline"
              disabled={!name.trim() || twice || !vpn.host || !status}
            >
              Add device
            </Button>
          </div>
        </form>
        {!vpn.host ? (
          <p className="mt-3 text-[13px] text-muted-foreground">
            Enter your public name or address above first.
          </p>
        ) : null}
      </Panel>
    </>
  );
}

export function VpnPage() {
  const { config, edit } = useDraft();
  const status = useVpn();
  const names = usePublicNames().data ?? [];
  const [port, setPort] = useState<string | null>(null);
  if (!config)
    return (
      <Page>
        <LoadingRows />
      </Page>
    );
  const net = config.networks.find((n) => n.parent === "vpn");
  const create = () =>
    edit((c) => {
      let i = 8;
      while (c.networks.some((n) => n.address.startsWith(`10.${i}.`))) i++;
      let id = "vpn";
      for (let k = 2; c.networks.some((n) => n.id === id); k++) id = `vpn${k}`;
      c.networks.push({
        id,
        name: "VPN",
        parent: "vpn",
        vlan: 0,
        address: `10.${i}.0.1/24`,
        access: "full",
        discover: false,
        dhcp: { mode: "off", start: "", end: "", leaseMinutes: 0, dns: [] },
      });
      c.vpn.port ||= 51820;
      c.vpn.host ||= names[0]?.name ?? "";
    });
  return (
    <Page>
      <PageHeader
        title="Remote access"
        description="Use your home network from anywhere, through an encrypted WireGuard tunnel."
        actions={
          net ? (
            <Button
              variant="outline"
              onClick={() => edit((c) => removeNetwork(c, net.id))}
            >
              Switch off
            </Button>
          ) : null
        }
      />
      {!net ? (
        <EmptyState
          icon={<KeyRound />}
          title="Remote access is off"
          description="It opens one port that answers only devices you added."
          action={<Button onClick={create}>Set up remote access</Button>}
        />
      ) : (
        <>
          <Panel
            title="Server"
            description="The network of the connected devices. Rules, limits, pauses and schedules work for it like for any other network."
          >
            <div className="grid items-start gap-4 sm:grid-cols-2">
              <TextField
                label="Public name or address"
                mono
                value={config.vpn.host}
                onChange={(v) => edit((c) => void (c.vpn.host = v.trim()))}
                placeholder="home.example.org"
                hint="Where devices find your house. If your address changes, set up a public name under Alerts & access."
              />
              <TextField
                label="Port (UDP)"
                mono
                inputMode="numeric"
                value={port ?? String(config.vpn.port)}
                onChange={(v) => {
                  setPort(v);
                  edit((c) => void (c.vpn.port = Number(v) || 0));
                }}
                onBlur={() => setPort(null)}
                hint="If another router stands in front of this one, forward this port there."
              />
              <TextField
                label="Router address in the VPN"
                mono
                value={net.address}
                onChange={(v) =>
                  edit((c) => {
                    const n = c.networks.find((x) => x.parent === "vpn");
                    if (n) n.address = v.trim();
                  })
                }
                disabled={config.vpn.peers.length > 0}
                hint={
                  config.vpn.peers.length
                    ? "Fixed while devices use this network."
                    : undefined
                }
              />
              <SelectField
                label="Devices can reach"
                value={net.access}
                onChange={(v) =>
                  edit((c) => {
                    const n = c.networks.find((x) => x.parent === "vpn");
                    if (n) n.access = v as Access;
                  })
                }
                options={ACCESS}
                hint={ACCESS.find((a) => a.value === net.access)?.hint}
              />
            </div>
          </Panel>
          <Peers net={net} status={status.data} />
        </>
      )}
    </Page>
  );
}
