import type { ColumnDef } from "@tanstack/react-table";
import { DataTable } from "@/components/kana/data-table";
import {
  ErrorBanner,
  LoadingRows,
  Page,
  PageHeader,
} from "@/components/kana/page";
import { ToneBadge } from "@/components/kana/status";
import { RelTime } from "@/components/kana/time";
import { useEvents, type Event } from "@/lib/api";

export const KINDS: Record<string, string> = {
  device: "Device",
  card: "Network card",
  config: "Configuration",
  service: "Service",
  security: "Security",
  internet: "Internet",
  schedule: "Pauses",
};
const level = (e: Event) =>
  e.level === "error" ? (
    <ToneBadge tone="destructive">Error</ToneBadge>
  ) : e.level === "warning" ? (
    <ToneBadge tone="warning">Warning</ToneBadge>
  ) : (
    <ToneBadge tone="muted">Info</ToneBadge>
  );
const columns: ColumnDef<Event, unknown>[] = [
  {
    id: "at",
    header: "When",
    accessorKey: "at",
    cell: ({ row }) => <RelTime value={row.original.at * 1000} />,
  },
  {
    id: "level",
    header: "Level",
    accessorKey: "level",
    cell: ({ row }) => level(row.original),
  },
  { id: "kind", header: "Type", accessorFn: (e) => KINDS[e.kind] ?? e.kind },
  {
    id: "text",
    header: "What happened",
    accessorKey: "text",
    enableSorting: false,
  },
];
const filters = [
  {
    key: "type",
    label: "Type",
    options: Object.entries(KINDS).map(([value, label]) => ({ value, label })),
    match: (e: Event, v: string) => e.kind === v,
  },
];

export function ActivityPage() {
  const q = useEvents();
  return (
    <Page wide>
      <PageHeader
        title="Activity"
        description="The last 500 events on this router."
      />
      {q.isError ? (
        <ErrorBanner message={q.error.message} onRetry={() => q.refetch()} />
      ) : null}
      {q.data ? (
        <DataTable
          label="Activity"
          columns={columns}
          data={q.data}
          getRowId={(e) => `${e.at}${e.kind}${e.text}`}
          searchText={(e) => e.text}
          filters={filters}
          empty={{ title: "Nothing has happened yet" }}
          renderCard={(e) => (
            <div className="flex flex-col items-start gap-1.5 text-[13px]">
              {level(e)}
              <span className="break-words">{e.text}</span>
              <RelTime
                value={e.at * 1000}
                className="text-xs text-muted-foreground"
              />
            </div>
          )}
        />
      ) : q.isPending ? (
        <LoadingRows />
      ) : null}
    </Page>
  );
}
