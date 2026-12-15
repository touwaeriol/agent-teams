import { useMutation, useQueryClient, type QueryClient, type QueryKey } from "@tanstack/vue-query";
import { computed } from "vue";
import { toast } from "@/lib/toast";

export function errorText(error: unknown): string {
  return error instanceof Error ? error.message : String(error);
}

export interface ActionOptions<T, V> {
  invalidate?: QueryKey[] | (() => QueryKey[]);
  success?: string | ((data: T) => string);
  onSuccess?: (data: T, vars: V) => void;
}

/**
 * A mutation with the platform's defaults: errors become a toast, listed
 * queries are refreshed and an optional success message is shown.
 * `invalidate` may be a function when the keys depend on reactive state.
 */
export function useAction<T = unknown, V = void>(fn: (vars: V) => Promise<T>, options: ActionOptions<T, V> = {}) {
  const client = useQueryClient();
  return useMutation<T, Error, V>({
    mutationFn: fn,
    onSuccess: (data, vars) => {
      const keys = typeof options.invalidate === "function" ? options.invalidate() : options.invalidate;
      keys?.forEach((queryKey) => client.invalidateQueries({ queryKey }));
      const message = typeof options.success === "function" ? options.success(data) : options.success;
      if (message) toast.success(message);
      options.onSuccess?.(data, vars);
    },
    onError: (e) => toast.error(errorText(e)),
  });
}

export interface OptimisticOptions<T, V, D> extends ActionOptions<T, V> {
  /** The cached query the change is shown in at once; changes to one key are sent one after another. */
  key: () => QueryKey;
  /** The cached data with the change applied (the click's intent). */
  apply: (data: D, vars: V) => D;
  /** The cache from the last answer; without it the key is refetched once nothing is left to send. */
  answer?: (data: T) => D;
}

/** Mutation options for {@link useOptimisticAction}: plain so they can be tested on a bare QueryClient. */
export function optimisticOptions<T, V, D>(client: QueryClient, fn: (vars: V) => Promise<T>, options: OptimisticOptions<T, V, D>) {
  const scope = JSON.stringify(options.key());
  const mutationKey = ["optimistic", scope];
  // Only the last change of a burst settles the cache: an earlier answer or a refetch must not undo a later tick.
  const last = () => client.isMutating({ mutationKey }) === 1;
  return {
    mutationKey,
    scope: { id: scope },
    mutationFn: fn,
    onMutate: async (vars: V) => {
      const queryKey = options.key();
      const previous = client.getQueryData<D>(queryKey);
      if (previous !== undefined) client.setQueryData<D>(queryKey, options.apply(previous, vars));
      await client.cancelQueries({ queryKey, exact: true });
      return { previous };
    },
    onSuccess: (data: T, vars: V) => {
      if (last()) {
        if (options.answer) client.setQueryData(options.key(), options.answer(data));
        else client.invalidateQueries({ queryKey: options.key() });
      }
      const keys = typeof options.invalidate === "function" ? options.invalidate() : options.invalidate;
      keys?.filter((k) => JSON.stringify(k) !== scope).forEach((queryKey) => client.invalidateQueries({ queryKey }));
      const message = typeof options.success === "function" ? options.success(data) : options.success;
      if (message) toast.success(message);
      options.onSuccess?.(data, vars);
    },
    onError: (e: Error, _vars: V, context: { previous?: D } | undefined) => {
      toast.error(errorText(e));
      if (!last()) return; // a later change still in the queue carries the whole state
      if (context?.previous !== undefined) client.setQueryData(options.key(), context.previous);
      client.invalidateQueries({ queryKey: options.key() });
    },
  };
}

/**
 * useAction for a tick box or switch: the change shows in the cache at once (no disabled controls,
 * no flash back), changes to the same query are sent in order, a failure toasts and rolls back.
 */
export function useOptimisticAction<T = unknown, V = void, D = unknown>(fn: (vars: V) => Promise<T>, options: OptimisticOptions<T, V, D>) {
  const client = useQueryClient();
  // computed: the key (and so the queue) follows a prop that names it, e.g. the project id.
  return useMutation<T, Error, V, { previous?: D }>(computed(() => optimisticOptions(client, fn, options)));
}
