// Exact's turn budget for the three answers a signed-in run saw dropped (docs/problems/turns-run-over-exacts-100-ms-budget-and-are-dropped-2026-11-28.md). Failure list, written first:
//  B1 app.ts exports `turnBudgets` as a constant map Exact can read: the three sources, each 100 to 1000 ms (Exact refuses the app outside that range).
//  B2 every source it names is one the contract sends as a mutation (a budget for a name nothing asks is dead text; a mutation is the kind that fails on its first overrun and is not retried).
//  B3 the map names no other source, and sign-out has the most Exact allows (a dropped sign-out leaves the account's data on the phone): a new entry is a new measurement, so it is added here with its evidence.
import { describe, expect, test } from 'bun:test';
import { readdirSync, readFileSync } from 'node:fs';
import { join } from 'node:path';

const here = import.meta.dir;

const app = readFileSync(join(here, 'app.ts'), 'utf8');
const line = /^export const turnBudgets = (\{[^}]*\});$/m.exec(app);
const budgets = line ? (JSON.parse(line[1].replace(/(\w+):/g, '"$1":')) as Record<string, number>) : {};

describe('turn budgets', () => {
  test('B1 a constant map, each budget inside what Exact accepts', () => {
    expect(line).not.toBeNull();
    for (const ms of Object.values(budgets)) { expect(ms).toBeGreaterThanOrEqual(100); expect(ms).toBeLessThanOrEqual(1000); }
  });
  test('B2 each named source is a mutation the contract sends', () => {
    const contracts = readdirSync(here).filter(f => f.endsWith('.contract') && !f.includes('.test.')).map(f => readFileSync(join(here, f), 'utf8')).join('\n').split('\n').filter(l => !l.trim().startsWith('//')).join('\n');
    expect(Object.keys(budgets).length).toBeGreaterThan(0);
    for (const name of Object.keys(budgets)) expect(new RegExp(`send \\w+ = ${name}\\(`).test(contracts)).toBe(true);
  });
  test('B3 the three measured sources and no other', () => {
    expect(budgets).toEqual({ radioHold: 400, radioWrite: 400, accountSignOut: 1000 });
  });
});
