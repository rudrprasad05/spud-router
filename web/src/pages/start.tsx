import { useState } from "react";
import { useNavigate } from "react-router";
import { LoadingRows, Page, PageHeader, Panel } from "@/components/kana/page";
import { SelectField, SwitchField, TextField } from "@/components/field";
import { Button } from "@/components/ui/button";
import {
  isCard,
  range,
  useInterfaces,
  type Config,
  type Interface,
  type Role,
} from "@/lib/api";
import { useDraft } from "@/lib/draft";
import { suggestRange } from "@/pages/networks";

const USES = [
  { value: "wan", label: "Internet: the modem or provider's box" },
  { value: "lan", label: "Home: a switch or access point" },
  { value: "ignore", label: "Not used" },
];

/** Three questions that lead from an empty router to a first plan. */
export function StartPage() {
  const ifs = useInterfaces().data?.filter(isCard);
  const { config, edit } = useDraft();
  const go = useNavigate();
  const [roles, setRoles] = useState<Record<string, Role>>({});
  const [address, setAddress] = useState<string | null>(null);
  const [dhcp, setDhcp] = useState(false);
  const [dns, setDns] = useState(false);
  if (!ifs || !config)
    return (
      <Page>
        <LoadingRows />
      </Page>
    );
  const role = (i: Interface): Role =>
    roles[i.mac] ??
    config.interfaces[i.mac] ??
    (i.suggested || (i.up ? "lan" : "ignore"));
  const homes = ifs.filter((i) => role(i) === "lan");
  const home = homes.find((i) => i.addresses.length) ?? homes[0];
  const fresh = !config.networks.length; // else only the cards are asked
  const at = address ?? home?.addresses[0] ?? "192.168.10.1/24";
  const wan = ifs.some((i) => role(i) === "wan");
  const finish = () => {
    edit((c: Config) => {
      for (const i of ifs) c.interfaces[i.mac] = role(i);
      if (home && fresh)
        c.networks.push({
          id: "home",
          name: "Home",
          parent: home.mac,
          vlan: 0,
          address: at,
          access: "full",
          discover: false,
          autoPorts: false,
          dhcp: {
            mode: dhcp ? "builtin" : "external",
            ...suggestRange(at),
            leaseMinutes: 720,
            dns: [],
          },
        });
      if (fresh) c.dns.mode = dns ? "builtin" : "external";
      c.timezone = Intl.DateTimeFormat().resolvedOptions().timeZone;
      c.mode = "managed";
    });
    void go("/");
  };
  return (
    <Page>
      <PageHeader
        title="Set up"
        description="A few questions, then you see exactly what would change. Nothing happens before you agree, and it undoes itself if you lose the connection."
      />
      <Panel title="1. What is plugged in where?">
        <div className="grid items-start gap-4 sm:grid-cols-2">
          {ifs.map((i) => (
            <SelectField
              key={i.mac}
              label={i.name}
              value={role(i)}
              onChange={(v) => setRoles({ ...roles, [i.mac]: v as Role })}
              options={USES}
              hint={[
                i.up ? "Connected" : "No cable",
                i.addresses[0],
                i.hasDefault ? "leads to the internet now" : "",
              ]
                .filter(Boolean)
                .join(", ")}
            />
          ))}
        </div>
      </Panel>
      {fresh ? (
        <>
          <Panel title="2. Router address at home">
            <TextField
              label="Address"
              mono
              value={at}
              onChange={setAddress}
              error={range(at) ? undefined : "Write it like 192.168.10.1/24."}
              hint="Keep the one it has, and no device notices a change."
            />
          </Panel>
          <Panel title="3. Who gives out addresses and names?">
            <div className="flex flex-col gap-4">
              <SwitchField
                label="This router gives out addresses (DHCP)"
                hint="Leave it off if Technitium, Pi-hole or another device does this already. Two at once cause trouble."
                checked={dhcp}
                onChange={setDhcp}
              />
              <SwitchField
                label="This router answers DNS"
                hint="Can also block advertising. Leave it off if a DNS server runs on this machine already."
                checked={dns}
                onChange={setDns}
              />
            </div>
          </Panel>
        </>
      ) : null}
      {!home || !wan ? (
        <p className="text-[13px] text-warning">
          {!home
            ? "Choose one card for home first."
            : "No card leads to the internet yet. You can go on and add it later."}
        </p>
      ) : null}
      <Button
        className="self-start"
        disabled={!home || (fresh && !range(at))}
        onClick={finish}
      >
        Prepare the change
      </Button>
    </Page>
  );
}
