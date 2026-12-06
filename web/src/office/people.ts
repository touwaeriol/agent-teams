// Ordering helpers for role members (instance number, template sort, name).
import type { OfficeEmployee } from "./types";

const NUM_SUFFIX = /(\d+)$/;

export type Sortable = Pick<OfficeEmployee, "id" | "name" | "role" | "sort" | "instance">;

export function instanceOf(e: Pick<OfficeEmployee, "name" | "instance">): number {
  if (e.instance !== undefined) return e.instance;
  const m = NUM_SUFFIX.exec(e.name);
  return m ? Number(m[1]) : 1;
}

const KEYS: Record<string, (a: Sortable, b: Sortable) => number> = {
  roleSort: (a, b) => (a.sort ?? 0) - (b.sort ?? 0) || a.role.localeCompare(b.role),
  instance: (a, b) => instanceOf(a) - instanceOf(b),
  name: (a, b) => a.name.localeCompare(b.name),
};

export function sortMembers<T>(list: T[], order: string[], person: (x: T) => Sortable = (x) => x as Sortable): T[] {
  return [...list].sort((x, y) => {
    const a = person(x);
    const b = person(y);
    for (const k of order) {
      const r = KEYS[k]?.(a, b) ?? 0;
      if (r) return r;
    }
    return a.id.localeCompare(b.id);
  });
}
