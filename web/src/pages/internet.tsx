import { useState } from "react";
import { ArrowDown, ArrowUp, Globe, Trash2 } from "lucide-react";
import { toast } from "sonner";
import { useQueryClient } from "@tanstack/react-query";
import {
  EmptyState,
  LoadingRows,
  Page,
  PageHeader,
  Panel,
} from "@/components/kana/page";
import { SpecList } from "@/components/kana/spec";
import { StatusBadge, ToneBadge } from "@/components/kana/status";
import { RelTime } from "@/components/kana/time";
import {
  SelectField,
  SpeedField,
  SwitchField,
  TextField,
} from "@/components/field";
import { Button } from "@/components/ui/button";
import { api, useWan, wanOrder, type Wan, type WanStatus } from "@/lib/api";
import { useDraft } from "@/lib/draft";
import { useTargets } from "@/pages/limits";
import { formatGB, formatSpeed } from "@/lib/format";

const health = (s?: WanStatus) =>
  !s || !s.connected
    ? { tone: "muted" as const, label: "Not connected" }
    : !s.internet
      ? { tone: "destructive" as const, label: "No internet" }
      : s.over
        ? { tone: "warning" as const, label: "Data used up" }
        : s.slow
          ? { tone: "warning" as const, label: "Slow" }
          : { tone: "success" as const, label: "Online" };

/** Things that act at once, without a draft: switching, testing and correcting. */
function useAct() {
  const qc = useQueryClient();
  const [busy, setBusy] = useState("");
  const act = async (what: string, path: string, body: object, ok: string) => {
    setBusy(what);
    try {
      await api("POST", path, body);
      toast.success(ok);
      return true;
    } catch (e) {
      toast.error((e as Error).message);
      return false;
    } finally {
      setBusy("");
      await qc.invalidateQueries({ queryKey: ["wan"] });
    }
  };
  return { busy, act };
}

function Correct({ s }: { s: WanStatus }) {
  const { busy, act } = useAct();
  const [gb, setGb] = useState("");
  const n = Number(gb.replace(",", "."));
  return (
    <form
      className="flex items-end gap-2"
      onSubmit={async (e) => {
        e.preventDefault();
        if (
          await act(
            "used",
            "wan/used",
            { mac: s.mac, gb: n },
            "Used data corrected",
          )
        )
          setGb("");
      }}
    >
      <TextField
        label="Used according to your provider (GB)"
        mono
        inputMode="decimal"
        value={gb}
        onChange={setGb}
        placeholder={(s.used / 1e9).toFixed(1)}
      />
      <Button
        type="submit"
        variant="outline"
        disabled={!gb || !Number.isFinite(n) || n < 0 || !!busy}
      >
        Correct
      </Button>
    </form>
  );
}

function Connection({
  w,
  s,
  index,
  total,
}: {
  w: Wan;
  s?: WanStatus;
  index: number;
  total: number;
}) {
  const { config, edit } = useDraft();
  const { busy, act } = useAct();
  const label = w.name || s?.interface || w.mac;
  const managed = config?.mode === "managed";
  const set = (p: Partial<Wan>) =>
    edit((c) => {
      c.wans = wanOrder(c).map((x) => (x.mac === w.mac ? { ...x, ...p } : x));
    });
  // A plan can only be shared with a connection that has its own, and not while others use this one's.
  const all = config ? wanOrder(config) : [];
  const others = all.some((o) => o.sharesWith === w.mac)
    ? []
    : all.filter((o) => o.mac !== w.mac && !o.sharesWith);
  const move = (by: number) =>
    edit((c) => {
      const l = wanOrder(c);
      [l[index], l[index + by]] = [l[index + by], l[index]];
      c.wans = l;
    });
  return (
    <Panel
      title={
        <span className="flex flex-wrap items-center gap-2">
          <span className="figures text-muted-foreground">{index + 1}</span>
          {label}
          {s?.active ? <ToneBadge tone="success">In use</ToneBadge> : null}
          {s?.pinned ? <ToneBadge tone="accent">By hand</ToneBadge> : null}
        </span>
      }
      description={s?.connected && !s.internet ? s.why : s?.interface}
      actions={
        <>
          <StatusBadge status={health(s)} />
          <Button
            variant="ghost"
            size="icon"
            aria-label={`Move ${label} up`}
            disabled={index === 0}
            onClick={() => move(-1)}
          >
            <ArrowUp />
          </Button>
          <Button
            variant="ghost"
            size="icon"
            aria-label={`Move ${label} down`}
            disabled={index === total - 1}
            onClick={() => move(1)}
          >
            <ArrowDown />
          </Button>
        </>
      }
      bodyClassName="flex flex-col gap-5"
    >
      <div className="flex flex-wrap gap-2">
        <Button
          disabled={
            !managed || !s?.connected || !!busy || (s.active && s.pinned)
          }
          onClick={() =>
            act(
              "use",
              "wan/select",
              { mac: w.mac },
              `Internet runs through ${label}`,
            )
          }
        >
          {busy === "use" ? "Checking…" : "Use now"}
        </Button>
        <Button
          variant="outline"
          disabled={!s?.connected || !!busy}
          onClick={() =>
            act("test", "wan/test", { mac: w.mac }, "Speed measured")
          }
        >
          {busy === "test" ? "Measuring, up to 20 s…" : "Test speed"}
        </Button>
      </div>
      <SpecList
        items={[
          [
            "Measured speed",
            s?.testedAt ? (
              <>
                {formatSpeed(s.down)} down
                {s.up ? `, ${formatSpeed(s.up)} up` : ""},{" "}
                <RelTime value={s.testedAt * 1000} />
              </>
            ) : (
              "Not tested yet"
            ),
          ],
          [
            "Used this month",
            s
              ? s.plan
                ? `${formatGB(s.used)} of ${formatGB(s.plan)}`
                : formatGB(s.used)
              : "…",
          ],
          [
            "Counts from zero on",
            s ? new Date(s.resetsAt * 1000).toLocaleDateString() : "…",
          ],
        ]}
      />
      <div className="grid items-start gap-4 sm:grid-cols-2">
        <TextField
          label="Name"
          value={w.name}
          onChange={(name) => set({ name })}
          placeholder={s?.interface}
          maxLength={40}
        />
        <SpeedField
          label="Minimum speed (Mbit/s)"
          empty="Not set"
          kbit={w.minDown}
          onChange={(minDown) => set({ minDown })}
          hint="Below this, another connection takes over. Small tests use a little data."
        />
        <SpeedField
          label="Download limit (Mbit/s)"
          kbit={w.down}
          onChange={(down) => set({ down })}
          hint="Set just below the real speed to keep calls smooth during downloads."
        />
        <SpeedField
          label="Upload limit (Mbit/s)"
          kbit={w.up}
          onChange={(up) => set({ up })}
        />
        {others.length ? (
          <SelectField
            label="Data plan"
            value={w.sharesWith || "own"}
            onChange={(v) => set({ sharesWith: v === "own" ? "" : v })}
            options={[
              { value: "own", label: "Its own" },
              ...others.map((o) => ({
                value: o.mac,
                label: `Shared with ${o.name || o.mac}`,
              })),
            ]}
          />
        ) : null}
        {w.sharesWith ? null : (
          <TextField
            label="Data plan per month (GB)"
            mono
            inputMode="numeric"
            placeholder="Unlimited"
            value={w.dataGb ? String(w.dataGb) : ""}
            onChange={(v) =>
              /^\d{0,6}$/.test(v) && set({ dataGb: Number(v || 0) })
            }
          />
        )}
        {w.dataGb && !w.sharesWith ? (
          <>
            <TextField
              label="Starts again on day"
              mono
              inputMode="numeric"
              value={w.resetDay ? String(w.resetDay) : ""}
              onChange={(v) =>
                /^\d{0,2}$/.test(v) && set({ resetDay: Number(v || 0) })
              }
              error={
                w.resetDay < 1 || w.resetDay > 28
                  ? "Choose a day from 1 to 28."
                  : undefined
              }
            />
            <SelectField
              label="When the data is used up"
              value={w.atLimit}
              onChange={(v) => set({ atLimit: v as Wan["atLimit"] })}
              options={[
                { value: "switch", label: "Prefer another connection" },
                { value: "stop", label: "Never use it for home devices" },
              ]}
              hint={
                w.atLimit === "stop"
                  ? "Without another connection, the house is offline until the plan starts again."
                  : "Still used when nothing else works."
              }
            />
          </>
        ) : null}
        {w.dataGb && !w.sharesWith && s ? <Correct s={s} /> : null}
      </div>
    </Panel>
  );
}

function Paths() {
  const { config, edit } = useDraft();
  const { name, options } = useTargets(config);
  const [p, setP] = useState({ target: "", wan: "", only: false });
  if (!config) return null;
  const lines = wanOrder(config).map((w, i) => ({
    value: w.mac,
    label: w.name || `Connection ${i + 1}`,
  }));
  lines.push(
    ...config.tunnels.map((t) => ({
      value: `vpn:${t.id}`,
      label: `VPN: ${t.name}`,
    })),
  );
  const line = (mac: string) =>
    lines.find((l) => l.value === mac)?.label ?? mac;
  return (
    <Panel
      title="Who uses which connection"
      description="Give a device or network its own connection. Everyone else follows the order above."
      bodyClassName="flex flex-col gap-4"
    >
      {wanOrder(config).length > 1 ? (
        <SwitchField
          label="Use all connections at the same time"
          hint="Spreads devices over every connection that works, by download limit if all have one. A single download does not get faster."
          checked={config.balance}
          onChange={(on) => edit((c) => void (c.balance = on))}
        />
      ) : null}
      <ul>
        {config.paths.map((x) => (
          <li
            key={x.target}
            className="flex items-center gap-3 border-b py-2 text-[13px] last:border-0"
          >
            <span className="min-w-0 flex-1">
              <span className="font-medium">{name(x.target)}</span>
              <span className="block text-xs text-muted-foreground">
                {line(x.wan)}
                {x.only
                  ? ", and no internet without it"
                  : ", another one when it fails"}
              </span>
            </span>
            <Button
              variant="ghost"
              size="icon"
              aria-label={`Remove choice for ${name(x.target)}`}
              onClick={() =>
                edit(
                  (c) =>
                    void (c.paths = c.paths.filter(
                      (y) => y.target !== x.target,
                    )),
                )
              }
            >
              <Trash2 />
            </Button>
          </li>
        ))}
      </ul>
      <form
        className="grid items-start gap-4 sm:grid-cols-2"
        onSubmit={(e) => {
          e.preventDefault();
          edit((c) => void c.paths.push(p));
          setP({ target: "", wan: "", only: false });
        }}
      >
        <SelectField
          label="Device or network"
          value={p.target}
          onChange={(target) => setP({ ...p, target })}
          options={options.filter(
            (o) => !config.paths.some((x) => x.target === o.value),
          )}
        />
        <SelectField
          label="Connection"
          value={p.wan}
          onChange={(wan) => setP({ ...p, wan })}
          options={lines}
        />
        <SwitchField
          label="Only this one"
          hint="No internet while it is down, instead of using another connection."
          checked={p.only}
          onChange={(only) => setP({ ...p, only })}
        />
        <Button
          type="submit"
          variant="outline"
          className="justify-self-start"
          disabled={!p.target || !p.wan}
        >
          Add
        </Button>
      </form>
    </Panel>
  );
}

export function InternetPage() {
  const { config, edit } = useDraft();
  const status = useWan().data;
  const { busy, act } = useAct();
  if (!config)
    return (
      <Page>
        <LoadingRows />
      </Page>
    );
  const list = wanOrder(config);
  const pinned = status?.find((s) => s.pinned);
  return (
    <Page>
      <PageHeader
        title="Internet"
        description="The first connection that works, is fast enough and has data left is used. Reorder them to change the priority."
        actions={
          pinned ? (
            <Button
              variant="outline"
              disabled={!!busy}
              onClick={() =>
                act("auto", "wan/select", { mac: "" }, "Automatic again")
              }
            >
              Back to automatic
            </Button>
          ) : null
        }
      />
      {config.mode !== "managed" && list.length ? (
        <p className="text-[13px] text-muted-foreground">
          spudrouter only watches now. Switching works after it takes over
          routing, under Settings.
        </p>
      ) : null}
      {list.map((w, i) => (
        <Connection
          key={w.mac}
          w={w}
          s={status?.find((s) => s.mac === w.mac)}
          index={i}
          total={list.length}
        />
      ))}
      {list.length > 1 || config.paths.length || config.tunnels.length ? (
        <Paths />
      ) : null}
      {list.length > 1 ? (
        <Panel title="Switching back">
          <div className="grid items-start gap-4 sm:grid-cols-2">
            <TextField
              label="Wait before switching back (minutes)"
              mono
              inputMode="numeric"
              placeholder="0"
              value={config.failbackMinutes ? `${config.failbackMinutes}` : ""}
              onChange={(v) =>
                /^\d{0,4}$/.test(v) &&
                edit((c) => void (c.failbackMinutes = Number(v || 0)))
              }
              hint="A better connection must work this long before it is used again. One that keeps failing waits longer by itself."
            />
          </div>
        </Panel>
      ) : null}
      {!list.length ? (
        <EmptyState
          icon={<Globe />}
          title="No internet connection yet"
          description="Give a network card the Internet role under Interfaces."
        />
      ) : null}
    </Page>
  );
}
