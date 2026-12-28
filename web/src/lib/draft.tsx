/**
 * Edits collect in a draft and go live together. Nothing on a page changes the router until
 * the owner has seen the plan, applied it, and confirmed that it still works.
 */
import {
  createContext,
  useCallback,
  useContext,
  useMemo,
  useState,
} from "react";
import { useQueryClient } from "@tanstack/react-query";
import { useConfig, type Config } from "@/lib/api";

type Ctx = {
  config: Config | undefined;
  live: Config | undefined;
  dirty: boolean;
  edit: (change: (c: Config) => void) => void;
  discard: () => void;
  reload: () => Promise<void>;
};
const DraftContext = createContext<Ctx | null>(null);

export function DraftProvider({ children }: { children: React.ReactNode }) {
  const live = useConfig().data;
  const qc = useQueryClient();
  const [draft, setDraft] = useState<Config | null>(null);
  const edit = useCallback(
    (change: (c: Config) => void) =>
      setDraft((d) => {
        const base = d ?? live;
        if (!base) return d;
        const next = structuredClone(base);
        change(next);
        return JSON.stringify(next) === JSON.stringify(live) ? null : next;
      }),
    [live],
  );
  const discard = useCallback(() => setDraft(null), []);
  const reload = useCallback(async () => {
    await qc.invalidateQueries();
  }, [qc]);
  const value = useMemo(
    () => ({
      config: draft ?? live,
      live,
      dirty: !!draft,
      edit,
      discard,
      reload,
    }),
    [draft, live, edit, discard, reload],
  );
  return (
    <DraftContext.Provider value={value}>{children}</DraftContext.Provider>
  );
}
export function useDraft() {
  const c = useContext(DraftContext);
  if (!c) throw new Error("DraftProvider is missing");
  return c;
}
