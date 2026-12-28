import { Cable, Wifi } from "lucide-react";
import {
  EmptyState,
  ErrorBanner,
  LoadingRows,
  Page,
  PageHeader,
  Panel,
} from "@/components/kana/page";
import { SpecList } from "@/components/kana/spec";
import { StatusBadge, ToneBadge } from "@/components/kana/status";
import { SelectField } from "@/components/field";
import { isCard, useInterfaces, type Interface, type Role } from "@/lib/api";
import { useDraft } from "@/lib/draft";
import { formatBytes } from "@/lib/format";

const ROLES = [
  { value: "wan", label: "Internet" },
  { value: "lan", label: "LAN" },
  { value: "ignore", label: "Not used" },
];
const roleName = (r: string) => ROLES.find((x) => x.value === r)?.label;

function Card({ i }: { i: Interface }) {
  const { config, edit } = useDraft();
  const role = config?.interfaces[i.mac];
  const used = config?.networks.filter((n) => n.parent === i.mac) ?? [];
  const Icon = i.kind === "wifi" ? Wifi : Cable;
  return (
    <Panel
      title={
        <span className="flex items-center gap-2">
          <Icon className="size-4 text-muted-foreground" aria-hidden />
          <span className="figures">{i.name}</span>
        </span>
      }
      description={[
        i.kind === "wifi" ? "Wi-Fi" : "Ethernet",
        i.bus.toUpperCase(),
        i.driver,
      ]
        .filter(Boolean)
        .join(" · ")}
      actions={
        <>
          {config && !role ? (
            <ToneBadge tone="warning">No role</ToneBadge>
          ) : null}
          <StatusBadge
            status={
              i.up
                ? { tone: "success", label: "Connected" }
                : { tone: "muted", label: "No link" }
            }
          />
        </>
      }
      bodyClassName="flex flex-col gap-4"
    >
      <SelectField
        label="Role"
        value={role ?? ""}
        onChange={(v) => edit((c) => void (c.interfaces[i.mac] = v as Role))}
        options={ROLES}
        hint={
          used.length && role !== "lan"
            ? `Used by ${used.map((n) => n.name).join(", ")}, which needs the LAN role.`
            : !role && i.suggested
              ? `Looks like ${roleName(i.suggested)}, judging by its current route.`
              : undefined
        }
      />
      <SpecList
        items={[
          ["Address", i.addresses.join(", ") || "None"],
          ["Gateway", i.gateway || "None"],
          ["Speed", i.speedMbps ? `${i.speedMbps} Mbit/s` : "Not reported"],
          ["Hardware address", i.mac],
          ["Received", formatBytes(i.rxBytes)],
          ["Sent", formatBytes(i.txBytes)],
          ["Errors", i.errors.toLocaleString()],
        ]}
      />
    </Panel>
  );
}

export function InterfacesPage() {
  const q = useInterfaces();
  const cards = q.data?.filter(isCard);
  const virtual =
    q.data?.filter((i) => ["vlan", "bridge", "tunnel"].includes(i.kind)) ?? [];
  return (
    <Page wide>
      <PageHeader
        title="Interfaces"
        description="New network cards appear here when you plug them in. A role belongs to the card itself, so it survives a different USB port or name."
      />
      {q.isError ? (
        <ErrorBanner message={q.error.message} onRetry={() => q.refetch()} />
      ) : null}
      {q.isPending ? <LoadingRows /> : null}
      {cards?.length === 0 ? (
        <EmptyState icon={<Cable />} title="No network cards found" />
      ) : null}
      <div className="grid items-start gap-6 md:grid-cols-2">
        {cards?.map((i) => (
          <Card key={i.mac} i={i} />
        ))}
      </div>
      {virtual.length ? (
        <Panel
          title="Virtual interfaces"
          description="VLANs, bridges and tunnels. They need no role."
        >
          <SpecList
            items={virtual.map((i) => [
              `${i.name} (${i.kind})`,
              i.addresses.join(", ") || "No address",
            ])}
          />
        </Panel>
      ) : null}
    </Page>
  );
}
