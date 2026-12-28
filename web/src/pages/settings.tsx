import { useState } from "react";
import { toast } from "sonner";
import { LoadingRows, Page, PageHeader, Panel } from "@/components/kana/page";
import { RelTime } from "@/components/kana/time";
import { SelectField, TextField } from "@/components/field";
import { Button } from "@/components/ui/button";
import { api, useRevisions, useStatus, type Config } from "@/lib/api";
import { useDraft } from "@/lib/draft";

function Mode() {
  const { config, edit } = useDraft();
  const s = useStatus().data;
  if (!config || !s) return <LoadingRows rows={2} />;
  const managed = config.mode === "managed";
  const ready =
    config.networks.length > 0 &&
    Object.values(config.interfaces).includes("wan");
  return (
    <div className="flex flex-wrap items-center gap-4">
      <p className="min-w-0 flex-1 text-[13px] text-muted-foreground">
        {managed
          ? "spudrouter owns its own firewall table, VLANs and addresses. Going back to observe mode removes exactly those, and leaves the host as it was."
          : !s.canManage
            ? "This container runs without the NET_ADMIN permission, so the kernel refuses every change. To take over, start it with the managed compose file."
            : ready
              ? "Only watching. When you take over, you see every change before it is applied."
              : "Only watching. To take over, give one card the Internet role and add a network first."}
      </p>
      <Button
        variant={managed ? "outline" : "default"}
        disabled={!managed && (!s.canManage || !ready)}
        onClick={() =>
          edit((c) => void (c.mode = managed ? "observe" : "managed"))
        }
      >
        {managed ? "Return to observing" : "Take over routing"}
      </Button>
    </div>
  );
}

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
    </div>
  );
}

function History() {
  const revisions = useRevisions().data;
  const { live, edit } = useDraft();
  if (!revisions) return <LoadingRows rows={2} />;
  if (!revisions.length)
    return (
      <p className="text-[13px] text-muted-foreground">
        Every change you keep is stored here.
      </p>
    );
  return (
    <ul>
      {revisions.slice(0, 20).map((r) => (
        <li
          key={r.revision}
          className="flex items-start gap-4 border-b py-2.5 text-[13px] last:border-0"
        >
          <span className="figures w-8 shrink-0 text-muted-foreground">
            {r.revision}
          </span>
          <span className="min-w-0 flex-1">
            {r.summary.join(". ") || "No visible change"}
            <br />
            <RelTime
              value={r.at * 1000}
              className="text-xs text-muted-foreground"
            />
          </span>
          {r.revision === live?.revision ? (
            <span className="text-xs text-muted-foreground">In use</span>
          ) : (
            <Button
              variant="outline"
              size="sm"
              onClick={() => {
                edit(
                  (c) =>
                    void Object.assign(c, r.config, {
                      revision: live?.revision,
                    }),
                );
                toast.info(
                  `Revision ${r.revision} is in your draft. Review it to make it live.`,
                );
              }}
            >
              Restore
            </Button>
          )}
        </li>
      ))}
    </ul>
  );
}

function Password() {
  const [current, setCurrent] = useState("");
  const [password, setPassword] = useState("");
  return (
    <form
      className="grid items-start gap-4 sm:grid-cols-2"
      onSubmit={async (e) => {
        e.preventDefault();
        try {
          await api("POST", "password", { current, password });
          setCurrent("");
          setPassword("");
          toast.success("Password changed. Other browsers are signed out.");
        } catch (err) {
          toast.error((err as Error).message);
        }
      }}
    >
      <TextField
        label="Current password"
        type="password"
        autoComplete="current-password"
        value={current}
        onChange={setCurrent}
      />
      <TextField
        label="New password"
        type="password"
        autoComplete="new-password"
        value={password}
        onChange={setPassword}
        hint="At least 10 characters."
      />
      <Button
        type="submit"
        variant="outline"
        className="justify-self-start"
        disabled={!current || password.length < 10}
      >
        Change password
      </Button>
    </form>
  );
}

export function SettingsPage() {
  return (
    <Page>
      <PageHeader title="Settings" />
      <Panel title="Operating mode">
        <Mode />
      </Panel>
      <Panel title="DNS">
        <Dns />
      </Panel>
      <Panel
        title="History"
        description="Restoring puts an old configuration in your draft for review."
      >
        <History />
      </Panel>
      <Panel title="Password">
        <Password />
      </Panel>
    </Page>
  );
}
