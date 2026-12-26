declare module "*/mock/app.mjs" {
  export function handle(req: unknown, res: unknown): Promise<void>;
}
declare module "*/mock/home.mjs" {
  export const GOALS: Record<string, string>;
  export const PLANS: Record<string, { confirmed: boolean; items: unknown[] }>;
}
declare module "*/mock/fixtures.mjs" {
  type Row = Record<string, unknown>;
  export const ago: (min: number) => string;
  export const projects: Row[];
  export const threads: Row[];
  export const deliverables: Row[];
  export const questions: Record<string, Row[]>;
}
