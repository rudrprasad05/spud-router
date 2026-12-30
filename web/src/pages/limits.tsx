import { useState } from "react";
import { Trash2 } from "lucide-react";
import { toast } from "sonner";
import { LoadingRows, Page, PageHeader, Panel } from "@/components/kana/page";
import { ToneBadge } from "@/components/kana/status";
import { SelectField, SpeedField, TextField } from "@/components/field";
import { Button } from "@/components/ui/button";
import {
  api,
  deviceName,
  setLimit,
  useDevices,
  usePauses,
  type Config,
  type Device,
} from "@/lib/api";
import { useDraft } from "@/lib/draft";
import { formatSpeed } from "@/lib/format";
import { cn } from "@/lib/utils";

const DAYS = ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"];
const WEEK = [1, 2, 3, 4, 5, 6, 0];

export function useTargets(config?: Config) {
  const devices = useDevices().data;
  const name = (t: string) => {
    const id = t.slice(t.indexOf(":") + 1);
    if (t.startsWith("network:"))
      return config?.networks.find((n) => n.id === id)?.name ?? id;
    const d = devices?.find((x) => x.id === id);
    return d ? label(d) : id.replace(/^ip:/, "");
  };
  const label = (d: Device) =>
    `${deviceName(d)}${d.ips[0] ? ` (${d.ips[0]})` : ""}`;
  const options = [
    ...(config?.networks ?? []).map((n) => ({
      value: `network:${n.id}`,
      label: `Network: ${n.name}`,
    })),
    ...(devices ?? [])
      .filter((d) => !d.repeater)
      .map((d) => ({ value: `device:${d.id}`, label: label(d) }))
      .sort((a, b) => a.label.localeCompare(b.label)),
  ];
  return { name, options };
}

function Remove({ label, onClick }: { label: string; onClick: () => void }) {
  return (
    <Button
      variant="ghost"
      size="icon"
      aria-label={`Remove ${label}`}
      onClick={onClick}
    >
      <Trash2 />
    </Button>
  );
}

function Limits() {
  const { config, edit } = useDraft();
  const { name, options } = useTargets(config);
  const [target, setTarget] = useState("");
  const [down, setDown] = useState(0);
  const [up, setUp] = useState(0);
  const [round, setRound] = useState(0);
  if (!config) return <LoadingRows rows={2} />;
  return (
    <>
      <ul>
        {config.limits.map((l) => (
          <li
            key={l.target}
            className="flex items-center gap-3 border-b py-2 text-[13px] last:border-0"
          >
            <div className="min-w-0 flex-1">
              <span className="font-medium">{name(l.target)}</span>
              <div className="figures text-xs text-muted-foreground">
                {l.down
                  ? `${formatSpeed(l.down)} down`
                  : "Download not limited"}
                , {l.up ? `${formatSpeed(l.up)} up` : "upload not limited"}
              </div>
            </div>
            <Remove
              label={`limit for ${name(l.target)}`}
              onClick={() =>
                edit((c) => setLimit(c, { target: l.target, down: 0, up: 0 }))
              }
            />
          </li>
        ))}
      </ul>
      <form
        className="mt-4 grid items-start gap-4 sm:grid-cols-2"
        onSubmit={(e) => {
          e.preventDefault();
          edit((c) => setLimit(c, { target, down, up }));
          setTarget("");
          setDown(0);
          setUp(0);
          setRound(round + 1);
        }}
      >
        <div className="sm:col-span-2">
          <SelectField
            label="Device or network"
            value={target}
            onChange={setTarget}
            options={options}
          />
        </div>
        <SpeedField
          key={`d${round}`}
          label="Download (Mbit/s)"
          kbit={down}
          onChange={setDown}
        />
        <SpeedField
          key={`u${round}`}
          label="Upload (Mbit/s)"
          kbit={up}
          onChange={setUp}
        />
        <Button
          type="submit"
          variant="outline"
          className="justify-self-start"
          disabled={!target || !(down || up)}
        >
          Set limit
        </Button>
      </form>
    </>
  );
}

function Schedules() {
  const { config, edit } = useDraft();
  const { name, options } = useTargets(config);
  const empty = {
    name: "",
    targets: [] as string[],
    days: [0, 1, 2, 3, 4, 5, 6],
    from: "21:00",
    to: "07:00",
  };
  const [f, setF] = useState(empty);
  if (!config) return <LoadingRows rows={2} />;
  const toggle = (d: number) =>
    setF({
      ...f,
      days: f.days.includes(d) ? f.days.filter((x) => x !== d) : [...f.days, d],
    });
  const taken = config.schedules.some((s) => s.name === f.name.trim());
  return (
    <>
      <ul>
        {config.schedules.map((s) => (
          <li
            key={s.name}
            className="flex items-center gap-3 border-b py-2 text-[13px] last:border-0"
          >
            <div className="min-w-0 flex-1">
              <span className="font-medium">{s.name}</span>
              <span className="figures ml-3 text-muted-foreground">
                {s.from} to {s.to},{" "}
                {s.days.length === 7
                  ? "every day"
                  : WEEK.filter((d) => s.days.includes(d))
                      .map((d) => DAYS[d])
                      .join(" ")}
              </span>
              <div className="text-xs text-muted-foreground">
                {s.targets.map(name).join(", ")}
              </div>
            </div>
            <Remove
              label={`schedule ${s.name}`}
              onClick={() =>
                edit(
                  (c) =>
                    void (c.schedules = c.schedules.filter(
                      (x) => x.name !== s.name,
                    )),
                )
              }
            />
          </li>
        ))}
      </ul>
      <form
        className="mt-4 grid items-start gap-4 sm:grid-cols-2"
        onSubmit={(e) => {
          e.preventDefault();
          edit(
            (c) =>
              void c.schedules.push({
                ...f,
                name: f.name.trim(),
                days: [...f.days].sort(),
              }),
          );
          setF(empty);
        }}
      >
        <TextField
          label="Name"
          value={f.name}
          onChange={(v) => setF({ ...f, name: v })}
          maxLength={40}
          error={taken ? "This name is used already." : undefined}
        />
        <SelectField
          label="Add a device or network"
          value=""
          onChange={(v) =>
            v &&
            !f.targets.includes(v) &&
            setF({ ...f, targets: [...f.targets, v] })
          }
          options={options.filter((o) => !f.targets.includes(o.value))}
        />
        {f.targets.length ? (
          <div className="flex flex-wrap gap-2 sm:col-span-2">
            {f.targets.map((t) => (
              <button
                key={t}
                type="button"
                aria-label={`Remove ${name(t)}`}
                onClick={() =>
                  setF({ ...f, targets: f.targets.filter((x) => x !== t) })
                }
              >
                <ToneBadge tone="accent">{name(t)} ×</ToneBadge>
              </button>
            ))}
          </div>
        ) : null}
        <TextField
          label="Internet off from"
          type="time"
          mono
          value={f.from}
          onChange={(from) => setF({ ...f, from })}
        />
        <TextField
          label="Until"
          type="time"
          mono
          value={f.to}
          onChange={(to) => setF({ ...f, to })}
          hint={f.to < f.from ? "On the next day." : undefined}
        />
        <div
          role="group"
          aria-label="Days on which it starts"
          className="flex flex-wrap gap-1.5 sm:col-span-2"
        >
          {WEEK.map((d) => (
            <button
              key={d}
              type="button"
              aria-pressed={f.days.includes(d)}
              onClick={() => toggle(d)}
              className={cn(
                "h-9 rounded-md border px-3 text-[13px] font-medium",
                f.days.includes(d)
                  ? "border-transparent bg-accent text-accent-foreground"
                  : "text-muted-foreground hover:bg-muted",
              )}
            >
              {DAYS[d]}
            </button>
          ))}
        </div>
        <Button
          type="submit"
          variant="outline"
          className="justify-self-start"
          disabled={
            !f.name.trim() ||
            taken ||
            !f.targets.length ||
            !f.days.length ||
            !f.from ||
            !f.to ||
            f.from === f.to
          }
        >
          Add schedule
        </Button>
      </form>
    </>
  );
}

function PauseNow() {
  const { live } = useDraft();
  const { name, options } = useTargets(live);
  const pauses = usePauses();
  const [target, setTarget] = useState("");
  const [minutes, setMinutes] = useState("60");
  const act = async (body: object) => {
    try {
      await api("POST", "pause", body);
      setTarget("");
    } catch (e) {
      toast.error((e as Error).message);
    }
    await pauses.refetch();
  };
  if (live?.mode !== "managed")
    return (
      <p className="text-[13px] text-muted-foreground">
        Available after spudrouter takes over routing.
      </p>
    );
  return (
    <>
      <ul>
        {(pauses.data?.now ?? []).map((t) => {
          const until = pauses.data?.byHand[t];
          return (
            <li
              key={t}
              className="flex items-center gap-3 border-b py-2 text-[13px] last:border-0"
            >
              <span className="min-w-0 flex-1">
                <span className="font-medium">{name(t)}</span>{" "}
                <span className="text-muted-foreground">
                  {until === undefined
                    ? "paused by a schedule"
                    : until
                      ? `paused until ${new Date(until * 1000).toLocaleString([], { weekday: "short", hour: "2-digit", minute: "2-digit" })}`
                      : "paused until you resume it"}
                </span>
              </span>
              {until !== undefined ? (
                <Button
                  variant="outline"
                  size="sm"
                  onClick={() => void act({ target: t, resume: true })}
                >
                  Resume
                </Button>
              ) : null}
            </li>
          );
        })}
      </ul>
      <form
        className="mt-3 grid items-end gap-3 sm:grid-cols-3"
        onSubmit={(e) => {
          e.preventDefault();
          void act({ target, minutes: Number(minutes) });
        }}
      >
        <SelectField
          label="Device or network"
          value={target}
          onChange={setTarget}
          options={options}
        />
        <SelectField
          label="For"
          value={minutes}
          onChange={setMinutes}
          options={[
            { value: "15", label: "15 minutes" },
            { value: "60", label: "1 hour" },
            { value: "180", label: "3 hours" },
            { value: "720", label: "12 hours" },
            { value: "0", label: "Until I resume it" },
          ]}
        />
        <Button
          type="submit"
          variant="outline"
          className="justify-self-start"
          disabled={!target}
        >
          Pause now
        </Button>
      </form>
    </>
  );
}

export function LimitsPage() {
  const { config } = useDraft();
  const zone = Intl.DateTimeFormat().resolvedOptions().timeZone;
  return (
    <Page>
      <PageHeader
        title="Limits & schedules"
        description="Only internet traffic is affected. Traffic inside your home always runs at full speed."
      />
      <Panel
        title="Pause the internet"
        description="Works at once, without a review. The home network keeps working."
      >
        <PauseNow />
      </Panel>
      <Panel
        title="Speed limits"
        description="If a device, its network and the internet connection all have limits, the strictest wins. Limits for a whole connection are under Internet."
      >
        <Limits />
      </Panel>
      <Panel
        title="Schedules"
        description={
          config && (config.timezone || "UTC") !== zone
            ? `Times are in ${config.timezone || "UTC"}, but this browser is in ${zone}. Change it under Settings.`
            : "Switch the internet off at set times. The home network keeps working."
        }
      >
        <Schedules />
      </Panel>
    </Page>
  );
}
