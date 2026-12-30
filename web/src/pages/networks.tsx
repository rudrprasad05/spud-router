import { useState } from "react";
import { Network as NetIcon, Pencil, Plus, Trash2 } from "lucide-react";
import { toast } from "sonner";
import {
  EmptyState,
  LoadingRows,
  Page,
  PageHeader,
  Panel,
} from "@/components/kana/page";
import { SpecList } from "@/components/kana/spec";
import { ToneBadge } from "@/components/kana/status";
import { SelectField, SwitchField, TextField } from "@/components/field";
import { Button } from "@/components/ui/button";
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetFooter,
  SheetHeader,
  SheetTitle,
} from "@/components/ui/sheet";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import {
  api,
  intToIp,
  isCard,
  range,
  removeNetwork,
  useDevices,
  useInterfaces,
  type Access,
  type Config,
  type Interface,
  type Network,
  type Service,
} from "@/lib/api";
import { useDraft } from "@/lib/draft";

export const ACCESS: { value: Access; label: string; hint: string }[] = [
  {
    value: "full",
    label: "Everything",
    hint: "Internet, this router and your other networks. For your own devices.",
  },
  {
    value: "internet",
    label: "Internet only",
    hint: "No access to your other networks or this panel. For guests.",
  },
  {
    value: "isolated",
    label: "Nothing",
    hint: "No internet and no other networks. Your own devices can still reach it. For cameras and smart home.",
  },
];
const DHCP = [
  { value: "builtin", label: "Built-in" },
  { value: "external", label: "Another server" },
  { value: "off", label: "Off" },
];

/** A sensible range: from .100 (or the middle of small networks) to near the end. */
export function suggestRange(address: string) {
  const r = range(address);
  if (!r) return { start: "", end: "" };
  const size = r.last - r.first;
  return size >= 200
    ? { start: intToIp(r.first + 99), end: intToIp(r.first + 198) }
    : { start: intToIp(r.first + Math.ceil(size / 2)), end: intToIp(r.last) };
}

function blank(config: Config, ifs: Interface[]): Network {
  const card = ifs.find((i) => config.interfaces[i.mac] === "lan");
  const free =
    card && !config.networks.some((n) => n.parent === card.mac && n.vlan === 0);
  // Take over the address the host already uses, so nothing on the network has to change.
  let address = free ? (card.addresses[0] ?? "") : "";
  for (let i = 10; !address && i < 250; i += 10)
    if (!config.networks.some((n) => n.address.startsWith(`192.168.${i}.`)))
      address = `192.168.${i}.1/24`;
  return {
    id: "",
    name: config.networks.some((n) => n.parent !== "vpn") ? "" : "Home",
    parent: card?.mac ?? "",
    vlan: free ? 0 : Math.max(10, ...config.networks.map((n) => n.vlan + 10)),
    address,
    access: "full",
    discover: false,
    autoPorts: false,
    dhcp: {
      mode: "external",
      ...suggestRange(address),
      leaseMinutes: 720,
      dns: [],
    },
  };
}

const newId = (name: string, taken: string[]) => {
  const base = (name.toLowerCase().replace(/[^a-z0-9]/g, "") || "net")
    .replace(/^(\d)/, "n$1")
    .slice(0, 12);
  let id = base;
  for (let i = 2; taken.includes(id); i++) id = base + i;
  return id;
};

function NetworkSheet({
  initial,
  onClose,
}: {
  initial: Network;
  onClose: () => void;
}) {
  const { config, edit } = useDraft();
  const ifs = (useInterfaces().data ?? []).filter(isCard);
  const [n, setN] = useState(initial);
  const [vlan, setVlan] = useState(String(initial.vlan));
  const [lease, setLease] = useState(String(initial.dhcp.leaseMinutes));
  const [dns, setDns] = useState(initial.dhcp.dns.join(", "));
  const [found, setFound] = useState<string | null>(null);
  const set = (p: Partial<Network>) => setN((v) => ({ ...v, ...p }));
  const setDhcp = (p: Partial<Network["dhcp"]>) =>
    setN((v) => ({ ...v, dhcp: { ...v.dhcp, ...p } }));
  const cards = ifs.filter((i) => config?.interfaces[i.mac] === "lan");
  const card = ifs.find((i) => i.mac === n.parent);
  const options = cards.map((i) => ({ value: i.mac, label: i.name }));
  if (n.parent && !options.some((o) => o.value === n.parent))
    options.push({
      value: n.parent,
      label: `${card?.name ?? n.parent} (not a LAN card)`,
    });

  const probe = async () => {
    if (!card) return;
    setFound("Looking…");
    try {
      const r = await api<{ servers: string[]; local: boolean }>(
        "POST",
        "dhcp-probe",
        { interface: card.name },
      );
      const all = [
        ...r.servers,
        ...(r.local ? ["a program on this router"] : []),
      ];
      setFound(
        all.length
          ? `Found: ${all.join(", ")}`
          : "No other DHCP server answered.",
      );
    } catch (e) {
      setFound((e as Error).message);
    }
  };
  const save = () => {
    const next: Network = {
      ...n,
      name: n.name.trim(),
      address: n.address.trim(),
      vlan: Number(vlan) || 0,
      id: n.id || newId(n.name, config?.networks.map((x) => x.id) ?? []),
      dhcp: {
        ...n.dhcp,
        leaseMinutes: Number(lease) || 0,
        dns: dns.split(/[\s,]+/).filter(Boolean),
      },
    };
    edit((c) => {
      const i = c.networks.findIndex((x) => x.id === next.id);
      if (i >= 0) c.networks[i] = next;
      else c.networks.push(next);
    });
    onClose();
  };
  return (
    <Sheet open onOpenChange={(o) => !o && onClose()}>
      <SheetContent>
        <SheetHeader>
          <SheetTitle>
            {initial.id ? `Edit ${initial.name}` : "Add network"}
          </SheetTitle>
          <SheetDescription>
            Changes go to your draft. Nothing is live until you review and
            apply.
          </SheetDescription>
        </SheetHeader>
        <form
          id="network"
          className="flex flex-col gap-4 px-5"
          onSubmit={(e) => {
            e.preventDefault();
            save();
          }}
        >
          <TextField
            label="Name"
            value={n.name}
            onChange={(name) => set({ name })}
            required
            maxLength={40}
          />
          <SelectField
            label="Network card"
            value={n.parent}
            onChange={(parent) => set({ parent })}
            options={options}
          />
          <TextField
            label="VLAN"
            mono
            inputMode="numeric"
            value={vlan}
            onChange={setVlan}
            hint="0 is the normal, untagged network. Other numbers need a switch or access point that supports VLANs."
          />
          <TextField
            label="Router address"
            mono
            required
            value={n.address}
            onChange={(address) => {
              set({ address });
              if (range(address)) setDhcp(suggestRange(address));
            }}
            error={
              n.address && !range(n.address)
                ? "Write it like 192.168.10.1/24."
                : undefined
            }
          />
          <SelectField
            label="Devices here can reach"
            value={n.access}
            onChange={(v) =>
              set({
                access: v as Access,
                autoPorts: v === "full" && n.autoPorts,
              })
            }
            options={ACCESS}
            hint={ACCESS.find((a) => a.value === n.access)?.hint}
          />
          <SwitchField
            label="Share announcements of printers, speakers and screens"
            hint="Networks with this switched on find each other's devices (mDNS). Who may connect stays the same."
            checked={n.discover}
            onChange={(discover) => set({ discover })}
          />
          {n.access === "full" ? (
            <SwitchField
              label="Devices may open ports to the internet"
              hint="Consoles, games and file sharing ask for this (UPnP, NAT-PMP). A device can only open ports to itself. You see them under Firewall."
              checked={n.autoPorts}
              onChange={(autoPorts) => set({ autoPorts })}
            />
          ) : null}
          <SelectField
            label="Addresses are given out by (DHCP)"
            value={n.dhcp.mode}
            onChange={(v) => setDhcp({ mode: v as Service })}
            options={DHCP}
            hint={
              n.dhcp.mode === "external"
                ? "Technitium, Pi-hole or another server on this network keeps doing it."
                : n.dhcp.mode === "off"
                  ? "Every device needs a fixed address."
                  : "Stop any other DHCP server on this network first."
            }
          />
          <div className="flex items-center gap-3">
            <Button
              type="button"
              variant="outline"
              size="sm"
              onClick={probe}
              disabled={!card || found === "Looking…"}
            >
              Find DHCP servers
            </Button>
            <span role="status" className="text-xs text-muted-foreground">
              {found}
            </span>
          </div>
          {n.dhcp.mode === "builtin" ? (
            <>
              <div className="grid grid-cols-2 gap-3">
                <TextField
                  label="First address"
                  mono
                  value={n.dhcp.start}
                  onChange={(start) => setDhcp({ start })}
                />
                <TextField
                  label="Last address"
                  mono
                  value={n.dhcp.end}
                  onChange={(end) => setDhcp({ end })}
                />
              </div>
              <TextField
                label="Lease time in minutes"
                mono
                inputMode="numeric"
                value={lease}
                onChange={setLease}
              />
              <TextField
                label="DNS servers"
                mono
                value={dns}
                onChange={setDns}
                placeholder="This router"
                hint="Separate several with commas. Leave empty to use this router."
              />
            </>
          ) : null}
        </form>
        <SheetFooter>
          <Button variant="outline" onClick={onClose}>
            Cancel
          </Button>
          <Button
            type="submit"
            form="network"
            disabled={!n.parent || !range(n.address)}
          >
            Add to draft
          </Button>
        </SheetFooter>
      </SheetContent>
    </Sheet>
  );
}

export function NetworksPage() {
  const { config, edit } = useDraft();
  const ifs = useInterfaces().data?.filter(isCard);
  const devices = useDevices().data;
  const [sheet, setSheet] = useState<Network | null>(null);
  if (!config || !ifs)
    return (
      <Page>
        <LoadingRows />
      </Page>
    );
  const nets = config.networks.filter((n) => n.parent !== "vpn");
  const hasLan = ifs.some((i) => config.interfaces[i.mac] === "lan");
  const add = () =>
    hasLan
      ? setSheet(blank(config, ifs))
      : toast.error(
          "Give a network card the LAN role first, under Interfaces.",
        );
  return (
    <Page>
      <PageHeader
        title="Networks & DHCP"
        description="One network per group of devices. Use VLANs to keep guests and cameras apart on the same cable."
        actions={
          <Button onClick={add}>
            <Plus /> Add network
          </Button>
        }
      />
      {nets.length === 0 ? (
        <EmptyState
          icon={<NetIcon />}
          title="No networks yet"
          description="Start with the one your devices use now. The form fills in the address this router already has."
        />
      ) : null}
      {nets.map((n) => {
        const card = ifs.find((i) => i.mac === n.parent);
        return (
          <Panel
            key={n.id}
            title={n.name}
            description={ACCESS.find((a) => a.value === n.access)?.hint}
            actions={
              <>
                {!card ? (
                  <ToneBadge tone="warning">Card missing</ToneBadge>
                ) : null}
                <Button
                  variant="ghost"
                  size="icon"
                  aria-label={`Edit ${n.name}`}
                  onClick={() => setSheet(n)}
                >
                  <Pencil />
                </Button>
                <Button
                  variant="ghost"
                  size="icon"
                  aria-label={`Remove ${n.name}`}
                  onClick={() => edit((c) => removeNetwork(c, n.id))}
                >
                  <Trash2 />
                </Button>
              </>
            }
          >
            <SpecList
              items={[
                ["Router address", n.address],
                [
                  "Card",
                  (card?.name ?? n.parent) + (n.vlan ? `, VLAN ${n.vlan}` : ""),
                ],
                [
                  "DHCP",
                  n.dhcp.mode === "builtin"
                    ? `${n.dhcp.start} to ${n.dhcp.end}`
                    : DHCP.find((d) => d.value === n.dhcp.mode)?.label,
                ],
              ]}
            />
          </Panel>
        );
      })}
      <Panel
        title="Reserved addresses"
        description="These devices always get the same address. Add one from the Devices page."
      >
        {config.reservations.length ? (
          <div className="overflow-x-auto">
            <Table aria-label="Reserved addresses">
              <TableHeader>
                <tr>
                  <TableHead>Name</TableHead>
                  <TableHead>Address</TableHead>
                  <TableHead>Hardware address</TableHead>
                  <TableHead aria-label="Actions" />
                </tr>
              </TableHeader>
              <TableBody>
                {config.reservations.map((r) => (
                  <TableRow key={r.mac}>
                    <TableCell>
                      {r.name ||
                        devices?.find((d) => d.id === r.mac)?.name ||
                        "Unnamed"}
                    </TableCell>
                    <TableCell className="figures">{r.ip}</TableCell>
                    <TableCell className="figures">{r.mac}</TableCell>
                    <TableCell className="text-right">
                      <Button
                        variant="ghost"
                        size="icon"
                        aria-label={`Remove reservation ${r.ip}`}
                        onClick={() =>
                          edit(
                            (c) =>
                              void (c.reservations = c.reservations.filter(
                                (x) => x.mac !== r.mac,
                              )),
                          )
                        }
                      >
                        <Trash2 />
                      </Button>
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </div>
        ) : (
          <p className="text-[13px] text-muted-foreground">No reservations.</p>
        )}
      </Panel>
      {sheet ? (
        <NetworkSheet initial={sheet} onClose={() => setSheet(null)} />
      ) : null}
    </Page>
  );
}
