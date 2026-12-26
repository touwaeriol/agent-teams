import { useQueryClient } from "@tanstack/vue-query";
import { observer } from "@/api/actions";
import { useAction } from "@/api/mutations";
import { keys } from "@/api/queries";

/** Hands a finding to the coordinator, ignores it or raises an ignored one again; the project is part of the call, as 撤销 may run after the page moved on. */
export function useMoveFinding() {
  const qc = useQueryClient();
  return useAction((v: { pid: string; fid: string; status: "handed" | "ignored" | "open" }) => observer.move(v.pid, v.fid, v.status), {
    onSuccess: (_f, { pid }) => [keys.home(pid), keys.observer(pid)].forEach((queryKey) => void qc.invalidateQueries({ queryKey })),
  });
}
