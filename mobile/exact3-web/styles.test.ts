// Failures: a theme value is still an unbounded CSS string, a role change
// loses its conditional, geometry is frozen or a row key is rewritten.
import {expect,test} from 'bun:test';
import {styles} from './styles.ts';

test('only web paint is projected, with every z rank reachable',()=>{
  const s=styles('    text title color=(chosen ? th.accent : th.fg) font-family=th.fontText\n    box left=f.x top=f.y width=f.w height=f.h z-index=f.z\n    for f in frames key=f.address:');
  expect(s).toContain('chosen ?');
  expect(s).toContain('#1440A6');
  expect(s).toContain('left=f.x top=f.y width=f.w height=f.h');
  expect(s).toContain('f.z == 14 ? 14 : 15');
  expect(s).toContain('key=f.address:');
});
