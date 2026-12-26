import {webPaint} from "./styles.ts";
import {slate} from './slate.ts';
import { wire } from "./wire.ts";
import { prepare } from "./prepare.ts";
// Exact migrate rewrites files in place. Operate only on fresh copies.
import { cpSync, mkdirSync, readFileSync, readdirSync, writeFileSync } from 'node:fs';
import { join, resolve } from 'node:path';

const lab = resolve(import.meta.dir, '../AutoradioLab');
export function stage(target: string) {
  mkdirSync(target);
  const {name, short_name, id, start_url, display, background_color, app, env, icons, host} =
    JSON.parse(readFileSync(join(lab, 'app.json'), 'utf8'));
  writeFileSync(join(target,'app.json'), JSON.stringify({
    name, short_name, id, start_url, display, background_color, app, env, icons, host: {web:host.web}, web_live_markdown:true, web_previews:{origin:"https://www.youtube.com"}, modules: ['app-sources'],
  }, null, 2));
  for (const file of readdirSync(lab)) {
    if (/\.test\.|^exact-stubs|^gen-build-info/.test(file)) continue;
    if (!/\.(contract|ts|png)$/.test(file) &&
        !['assets','themes','layouts','strings','passkey-apps.json','choir-desk-snapshot.json'].includes(file)) continue;
    cpSync(join(lab,file),join(target,file),{recursive:true,dereference:true});
  }
  for (const rel of ['ago/ago.contract','signrule/sign-rule.contract']) cpSync(join(lab,rel),join(target,rel));
  prepare(target);
  wire(target);
}

if (import.meta.main) {
  const target = process.argv[2];
  if (!target) throw Error('Supply a new staging directory outside the checkout');
  stage(resolve(target));
  const failures: string[] = [];
  for (const file of readdirSync(target,{recursive:true}).filter(f=>f.endsWith('.contract'))) {
    const result = Bun.spawnSync(['exact','migrate',file,'--write'], {cwd:resolve(target)});
    if (!result.success) {
      failures.push(file);
      console.error(file, result.stderr.toString(), result.stdout.toString());
    }
  }
  if (!failures.length) slate(resolve(target));
  if (!failures.length) webPaint(resolve(target));
  if (failures.length) throw Error('Migration failed for ' + failures.length + ' files');
}
