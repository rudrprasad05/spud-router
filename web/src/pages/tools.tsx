import { useState } from "react";
import { toast } from "sonner";
import { Page, PageHeader, Panel } from "@/components/kana/page";
import { SelectField, TextField } from "@/components/field";
import { Button } from "@/components/ui/button";
import {
  api,
  deviceName,
  download,
  useDevices,
  useInterfaces,
  type Hop,
} from "@/lib/api";

function Reach() {
  const [target, setTarget] = useState("");
  const [busy, setBusy] = useState("");
  const [result, setResult] = useState<{
    address: string;
    hops: Hop[];
    ping: boolean;
  } | null>(null);
  const run = async (ping: boolean) => {
    setBusy(ping ? "ping" : "trace");
    setResult(null);
    try {
      const r = await api<{ address: string; hops: Hop[] }>(
        "POST",
        "tools/trace",
        { target, ping },
      );
      setResult({ ...r, ping });
    } catch (e) {
      toast.error((e as Error).message);
    }
    setBusy("");
  };
  return (
    <>
      <form
        className="grid items-end gap-3 sm:grid-cols-2"
        onSubmit={(e) => {
          e.preventDefault();
          void run(true);
        }}
      >
        <TextField
          label="Address or name"
          mono
          value={target}
          onChange={setTarget}
          placeholder="1.1.1.1"
        />
        <div className="flex gap-2">
          <Button
            type="submit"
            variant="outline"
            disabled={!target.trim() || !!busy}
          >
            {busy === "ping" ? "Asking…" : "Ping"}
          </Button>
          <Button
            type="button"
            variant="outline"
            disabled={!target.trim() || !!busy}
            onClick={() => void run(false)}
          >
            {busy === "trace" ? "Following…" : "Show the way"}
          </Button>
        </div>
      </form>
      {result ? (
        <ol
          className="mt-4 text-[13px]"
          aria-label={`Answers for ${result.address}`}
        >
          {result.hops.map((h, i) => (
            <li
              key={i}
              className="figures flex gap-4 border-b py-1.5 last:border-0"
            >
              <span className="w-8 text-muted-foreground">
                {result.ping ? i + 1 : h.ttl}
              </span>
              <span className="min-w-0 flex-1">{h.address || "No answer"}</span>
              <span>{h.address ? `${h.ms.toFixed(1)} ms` : ""}</span>
            </li>
          ))}
        </ol>
      ) : null}
    </>
  );
}

function Capture() {
  const cards = useInterfaces().data ?? [];
  const devices = useDevices().data ?? [];
  const [card, setCard] = useState("");
  const [device, setDevice] = useState("all");
  const [seconds, setSeconds] = useState("15");
  const [busy, setBusy] = useState(false);
  const run = async () => {
    setBusy(true);
    try {
      await download("tools/capture", `${card}.pcap`, {
        interface: card,
        address: device === "all" ? "" : device,
        seconds: Number(seconds),
      });
    } catch (e) {
      toast.error((e as Error).message);
    }
    setBusy(false);
  };
  return (
    <div className="grid items-end gap-3 sm:grid-cols-2">
      <SelectField
        label="Card"
        value={card}
        onChange={setCard}
        options={cards
          .filter((c) => c.up)
          .map((c) => ({ value: c.name, label: c.name }))}
      />
      <SelectField
        label="Device"
        value={device}
        onChange={setDevice}
        options={[
          { value: "all", label: "All" },
          ...devices
            .filter((d) => d.online && d.ips[0])
            .map((d) => ({
              value: d.ips[0],
              label: `${deviceName(d)} (${d.ips[0]})`,
            })),
        ]}
      />
      <SelectField
        label="Time"
        value={seconds}
        onChange={setSeconds}
        options={["5", "15", "30", "60"].map((v) => ({
          value: v,
          label: `${v} seconds`,
        }))}
      />
      <Button
        variant="outline"
        className="justify-self-start"
        disabled={!card || busy}
        onClick={() => void run()}
      >
        {busy ? "Recording…" : "Record and download"}
      </Button>
    </div>
  );
}

export function ToolsPage() {
  return (
    <Page>
      <PageHeader
        title="Tools"
        description="Find out why something does not work."
      />
      <Panel
        title="Reach an address"
        description="Asked by the router itself, through the connection in use."
      >
        <Reach />
      </Panel>
      <Panel
        title="Record traffic"
        description="A file for Wireshark, up to 50 MB. It can hold private data of the people on your network, so record only what you need."
      >
        <Capture />
      </Panel>
    </Page>
  );
}
