import { useEffect, useState } from "react";
import { NavLink, Navigate, Outlet, useLocation } from "react-router";
import {
  Activity,
  Bell,
  Cable,
  ChartColumn,
  Gauge,
  Globe,
  BookText,
  KeyRound,
  LayoutGrid,
  LogOut,
  Menu,
  MonitorSmartphone,
  Network,
  Settings,
  Shield,
  Wrench,
} from "lucide-react";
import { toast } from "sonner";
import { useQueryClient } from "@tanstack/react-query";
import { Brand } from "@/components/kana/brand";
import { Button } from "@/components/ui/button";
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetFooter,
  SheetHeader,
  SheetTitle,
} from "@/components/ui/sheet";
import { LoadingRows } from "@/components/kana/page";
import { DraftProvider, useDraft } from "@/lib/draft";
import { api, useSession, useStatus, type Plan } from "@/lib/api";
import { useNow } from "@/hooks/use-now";
import { cn } from "@/lib/utils";

const NAV = [
  { group: "Monitor", to: "/", label: "Overview", icon: LayoutGrid },
  {
    group: "Monitor",
    to: "/devices",
    label: "Devices",
    icon: MonitorSmartphone,
  },
  { group: "Monitor", to: "/usage", label: "Data usage", icon: ChartColumn },
  { group: "Monitor", to: "/activity", label: "Activity", icon: Activity },
  { group: "Monitor", to: "/tools", label: "Tools", icon: Wrench },
  { group: "Configure", to: "/internet", label: "Internet", icon: Globe },
  {
    group: "Configure",
    to: "/limits",
    label: "Limits & schedules",
    icon: Gauge,
  },
  { group: "Configure", to: "/interfaces", label: "Interfaces", icon: Cable },
  {
    group: "Configure",
    to: "/networks",
    label: "Networks & DHCP",
    icon: Network,
  },
  { group: "Configure", to: "/dns", label: "DNS & blocking", icon: BookText },
  { group: "Configure", to: "/vpn", label: "VPN", icon: KeyRound },
  { group: "Configure", to: "/firewall", label: "Firewall", icon: Shield },
  {
    group: "Configure",
    to: "/connect",
    label: "Alerts & access",
    icon: Bell,
  },
  { group: "Configure", to: "/settings", label: "Settings", icon: Settings },
];

function Sidebar({ onNavigate }: { onNavigate?: () => void }) {
  const qc = useQueryClient();
  const status = useStatus().data;
  return (
    <div className="flex h-full flex-col gap-5 p-3">
      <div className="px-1 pt-1">
        <Brand />
      </div>
      <nav
        aria-label="Primary"
        className="flex min-h-0 flex-1 flex-col gap-4 overflow-y-auto"
      >
        {["Monitor", "Configure"].map((g) => (
          <div key={g} className="flex flex-col gap-0.5">
            <div className="eyebrow px-3 pb-1 text-muted-foreground">{g}</div>
            {NAV.filter((n) => n.group === g).map((n) => (
              <NavLink
                key={n.to}
                to={n.to}
                end
                onClick={onNavigate}
                className={({ isActive }) =>
                  cn(
                    "relative flex h-10 items-center gap-2.5 rounded-md px-3 text-[13px] font-medium md:h-9",
                    isActive
                      ? "bg-accent text-accent-foreground [&_svg]:text-primary"
                      : "text-foreground/80 hover:bg-muted",
                  )
                }
              >
                {({ isActive }) => (
                  <>
                    {isActive ? (
                      <span
                        aria-hidden
                        className="absolute inset-y-1.5 left-0 w-[3px] rounded-r bg-primary"
                      />
                    ) : null}
                    <n.icon className="size-4" aria-hidden />
                    {n.label}
                  </>
                )}
              </NavLink>
            ))}
          </div>
        ))}
      </nav>
      <div className="flex items-center justify-between border-t pt-2">
        <span className="figures px-3 text-xs text-muted-foreground">
          {status?.version}
        </span>
        <Button
          variant="ghost"
          size="sm"
          onClick={async () => {
            await api("POST", "logout").catch(() => {});
            await qc.resetQueries();
          }}
        >
          <LogOut /> Sign out
        </Button>
      </div>
    </div>
  );
}

const banner =
  "flex flex-wrap items-center gap-x-4 gap-y-2 border-b px-4 py-2.5 text-[13px] font-medium md:px-6";

/** After applying: keep it, or it undoes itself. The deadline is the router's clock, not the browser's. */
function ConfirmBanner() {
  const status = useStatus();
  const { reload, discard } = useDraft();
  const now = useNow(1000);
  const [busy, setBusy] = useState(false);
  const s = status.data;
  if (!s?.engine.pendingDeadline) return null;
  const left = Math.max(
    0,
    Math.round(
      s.engine.pendingDeadline - s.now - (now - status.dataUpdatedAt) / 1000,
    ),
  );
  const act = async (path: string, done: string) => {
    setBusy(true);
    try {
      await api("POST", path);
      toast.success(done);
      if (path === "confirm") discard();
    } catch (e) {
      toast.error((e as Error).message);
    }
    await reload();
    setBusy(false);
  };
  return (
    <div role="alert" className={cn(banner, "bg-warning-soft text-warning")}>
      <span className="min-w-0 flex-1">
        The change is live. Check that your internet still works. It undoes
        itself in <span className="figures">{left}</span> seconds.
      </span>
      <Button
        variant="outline"
        size="sm"
        disabled={busy}
        onClick={() => act("rollback", "Change undone")}
      >
        Undo now
      </Button>
      <Button
        size="sm"
        disabled={busy}
        onClick={() => act("confirm", "Change kept")}
      >
        Keep change
      </Button>
    </div>
  );
}

/** The updater runs on the host, where nobody looks. Say here when it cannot do its job. */
function UpdateBanner() {
  const u = useStatus().data?.update;
  if (
    !u ||
    u.state === "current" ||
    u.state === "waiting" ||
    (u.state === "updated" && !u.text)
  )
    return null;
  return (
    <div role="status" className={cn(banner, "bg-warning-soft text-warning")}>
      <span className="min-w-0 flex-1">
        {u.state === "error"
          ? `The last update check failed: ${u.text}`
          : `${u.version}: ${u.text}`}
      </span>
      {u.state === "held" || u.state === "failed" ? (
        <span className="figures text-xs">
          sudo /opt/spudrouter/spudrouter-update --retry
        </span>
      ) : null}
    </div>
  );
}

function ViewerBanner() {
  if (!useSession().data?.viewer) return null;
  return (
    <div role="status" className={cn(banner, "bg-muted text-muted-foreground")}>
      You may look, but only the owner can change something.
    </div>
  );
}

function DraftBanner({ onReview }: { onReview: () => void }) {
  const { dirty, discard } = useDraft();
  const pending = useStatus().data?.engine.pendingDeadline;
  if (!dirty || pending) return null;
  return (
    <div
      role="status"
      className={cn(banner, "bg-accent text-accent-foreground")}
    >
      <span className="min-w-0 flex-1">
        You have changes that are not live yet.
      </span>
      <Button variant="outline" size="sm" onClick={discard}>
        Discard
      </Button>
      <Button size="sm" onClick={onReview}>
        Review changes
      </Button>
    </div>
  );
}

function List({
  title,
  items,
  tone,
}: {
  title: string;
  items: string[];
  tone?: string;
}) {
  if (!items.length) return null;
  return (
    <section className={cn("rounded-md p-3", tone)}>
      <h3 className="text-sm">{title}</h3>
      <ul className="mt-1 list-disc pl-5 text-[13px]">
        {items.map((s) => (
          <li key={s}>{s}</li>
        ))}
      </ul>
    </section>
  );
}

function Review({
  open,
  onOpenChange,
}: {
  open: boolean;
  onOpenChange: (o: boolean) => void;
}) {
  const { config, live, reload } = useDraft();
  const [plan, setPlan] = useState<Plan | null>(null);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    if (!open || !config) return;
    let on = true;
    setPlan(null);
    setError("");
    api<Plan>("POST", "plan", config).then(
      (p) => on && setPlan(p),
      (e) => on && setError(e.message),
    );
    return () => {
      on = false;
    };
  }, [open, config]);
  const stale = !!config && !!live && config.revision !== live.revision;
  const apply = async () => {
    setBusy(true);
    try {
      await api("POST", "apply", config);
      onOpenChange(false);
    } catch (e) {
      setError((e as Error).message);
    }
    await reload();
    setBusy(false);
  };
  return (
    <Sheet open={open} onOpenChange={onOpenChange}>
      <SheetContent className="max-w-lg">
        <SheetHeader>
          <SheetTitle>Review changes</SheetTitle>
          <SheetDescription>
            Checked against the router as it is now. After you apply, you have
            60 seconds to keep the change, or five minutes if the router's
            address changes.
          </SheetDescription>
        </SheetHeader>
        <div className="flex flex-col gap-4 px-5">
          {error ? (
            <List
              title="Not possible"
              items={[error]}
              tone="bg-destructive-soft text-destructive"
            />
          ) : null}
          {stale ? (
            <List
              title="Out of date"
              items={[
                "The configuration changed since you started. Discard your edits and make them again.",
              ]}
              tone="bg-warning-soft text-warning"
            />
          ) : null}
          {!plan && !error ? (
            <>
              <p className="text-[13px] text-muted-foreground">
                Checking rules, ports and other DHCP servers. This takes a few
                seconds.
              </p>
              <LoadingRows rows={3} />
            </>
          ) : null}
          {plan ? (
            <>
              <List
                title="Fix these first"
                items={plan.errors}
                tone="bg-destructive-soft text-destructive"
              />
              <List
                title="Be aware"
                items={plan.warnings}
                tone="bg-warning-soft text-warning"
              />
              <List title="What changes" items={plan.steps} tone="border" />
              {[
                ["Firewall rules (nftables)", plan.nft],
                ["DHCP and DNS (dnsmasq)", plan.dnsmasq],
              ].map(([t, text]) =>
                text ? (
                  <details
                    key={t}
                    className="rounded-md border p-3 text-[13px]"
                  >
                    <summary className="cursor-pointer font-medium">
                      {t}
                    </summary>
                    <pre className="figures mt-2 max-h-80 overflow-auto text-[11px] leading-4">
                      {text}
                    </pre>
                  </details>
                ) : null,
              )}
            </>
          ) : null}
        </div>
        <SheetFooter>
          <Button variant="outline" onClick={() => onOpenChange(false)}>
            Back to editing
          </Button>
          <Button
            disabled={busy || stale || !plan || plan.errors.length > 0}
            onClick={apply}
          >
            {busy ? "Applying…" : "Apply"}
          </Button>
        </SheetFooter>
      </SheetContent>
    </Sheet>
  );
}

function Frame() {
  const [drawer, setDrawer] = useState(false);
  const [review, setReview] = useState(false);
  const status = useStatus();
  const loc = useLocation();
  useEffect(() => window.scrollTo(0, 0), [loc.pathname]);
  const title = NAV.find((n) => n.to === loc.pathname)?.label ?? "";
  return (
    <>
      <a
        href="#main"
        className="sr-only focus:not-sr-only focus:fixed focus:left-2 focus:top-2 focus:z-[80] focus:rounded-md focus:bg-card focus:px-3 focus:py-2"
      >
        Skip to content
      </a>
      <aside
        aria-label="Sidebar"
        className="fixed inset-y-0 left-0 z-30 hidden w-sidebar border-r bg-card lg:block"
      >
        <Sidebar />
      </aside>
      <Sheet open={drawer} onOpenChange={setDrawer}>
        <SheetContent side="left" className="gap-0 p-0">
          <SheetTitle className="sr-only">Navigation</SheetTitle>
          <SheetDescription className="sr-only">Pages</SheetDescription>
          <Sidebar onNavigate={() => setDrawer(false)} />
        </SheetContent>
      </Sheet>
      <div className="flex min-h-screen flex-col lg:pl-sidebar">
        <div className="sticky top-0 z-20 bg-background">
          <header className="flex h-topbar items-center gap-2 border-b px-3 lg:hidden">
            <Button
              variant="ghost"
              size="icon"
              aria-label="Open navigation"
              onClick={() => setDrawer(true)}
            >
              <Menu />
            </Button>
            <span className="font-medium">{title}</span>
          </header>
          {status.isError ? (
            <div
              role="alert"
              className={cn(banner, "bg-destructive-soft text-destructive")}
            >
              {status.error.message} The page shows the last known state.
            </div>
          ) : status.data?.engine.error ? (
            <div
              role="alert"
              className={cn(banner, "bg-destructive-soft text-destructive")}
            >
              The configuration is not fully active: {status.data.engine.error}
            </div>
          ) : null}
          <ViewerBanner />
          <UpdateBanner />
          <ConfirmBanner />
          <DraftBanner onReview={() => setReview(true)} />
        </div>
        <main id="main" tabIndex={-1} className="flex-1 outline-none">
          <Outlet />
        </main>
      </div>
      <Review open={review} onOpenChange={setReview} />
    </>
  );
}

export function AppShell() {
  const s = useSession();
  if (s.isPending) return null;
  if (!s.data?.signedIn) return <Navigate to="/login" replace />;
  return (
    <DraftProvider>
      <Frame />
    </DraftProvider>
  );
}
