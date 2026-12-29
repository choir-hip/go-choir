import {test,expect} from 'bun:test'
import {fallbackChoirDeskV4Bundles} from '../AutoradioLab/choir-desk-v4-model.ts'
import {deskPage} from './desk.ts'
const sample={schemaVersion:'choir.desk.textures.v4',tier:'public',textures:fallbackChoirDeskV4Bundles(),measuredAt:'2026-12-29T06:00:00Z'}
test('all public panels evaluate, stale is explicit, owner and incomplete bundles refuse',()=>{
 const view=deskPage(sample,Date.parse(sample.measuredAt))
 expect(view.stale).toBe(false)
 for(const name of ['Briefing','Health','Architecture'])expect(view.rows.some(row=>row.section===name)).toBe(true)
 expect(deskPage(sample,0).stale).toBe(true)
 expect(()=>deskPage({...sample,tier:'owner'},0)).toThrow()
 expect(()=>deskPage({...sample,textures:sample.textures.slice(1)},0)).toThrow()
})
