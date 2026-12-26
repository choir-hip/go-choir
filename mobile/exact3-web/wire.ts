import {readFileSync,writeFileSync} from 'node:fs';
import {join} from 'node:path';

// Apply before Slate migration. Refuse upstream drift instead of silently losing a binding.
export function wire(target:string) {
  function rewrite(file:string, edits:[string,string][]) {
    const path=join(target,file);
    let src=readFileSync(path,'utf8');
    for (const [before,after] of edits) {
      if (src.split(before).length !== 2) throw Error('Expected one '+before+' in '+file);
      src=src.replace(before,()=>after);
    }
    writeFileSync(path,src);
  }
  rewrite('radio-follow.ts', [['export { NO_PLACE };',`export { NO_PLACE };
export function visualSentence(rawDeck: unknown, rawAir: unknown): number {
  const ds = readState(rawDeck), air = readAir(rawAir);
  if (!owns(ds, air, ['playing'])) return -1;
  const say = sayingOf(ds.place, air.handedText);
  return say ? entrySpans(air.handedText).findIndex(s => s.s <= say.at && say.at < s.e) : -1;
}`]]);
  rewrite('radio-page.ts', [['function readSheet(', 'export function readSheet(']]);
  rewrite('pages.ts',[
    ["export const RADIO =",`import {loadDesktop, DESK_BREAKPOINT} from './desk-layout.ts';
export const RADIO =`],
    ['        if (!launchDeepLinkRead) {',`        if (!cachedRemoteDesktop() && onWeb() && globalThis.innerWidth >= DESK_BREAKPOINT) {
          const savedDesk = await loadDesktop(storage,{width:globalThis.innerWidth,height:globalThis.innerHeight});
          if (mine !== epoch) return;
          if (savedDesk.ownerDigest === localOwnerDigest) {
            for (const frame of savedDesk.frames) {
              if (!pages.some(p=>p.address===frame.address)) openRoute(frame.address);
            }
            if (savedDesk.focus && pages.some(p=>p.address===savedDesk.focus)) focusLocked(savedDesk.focus);
          }
        }
        if (!launchDeepLinkRead) {`],
  ]);
  rewrite('members-stack.contract',[
    ['  action focusPage(address: string)\n    let addr = canonicalAddr(address)\n    order = [addr].concat(order.filter(a => a != addr))\n    deskShow(addr)',
     `  action focusPage(address: string)
    deskShow(canonicalAddr(address))
    focusShownPage(address)
  action focusShownPage(address: string)
    let addr = canonicalAddr(address)
    order = [addr].concat(order.filter(a => a != addr))`],
  ]);
  const desk=join(target,'members-deskstage.contract');
  writeFileSync(desk,readFileSync(desk,'utf8').replaceAll('focusPage(', 'focusShownPage('));
  rewrite('members-files.contract',[
    ['showFile(src, title=name)','saveFile("original", src, name)'],
  ]);
  rewrite('members-deskstage.contract',[
    // The previous minimize may still be publishing a different pg.top.
    ['      if pg.top != address\n        focusShownPage(address)\n\n  // Close a non-fixed window',
     '      focusShownPage(address)\n\n  // Close a non-fixed window'],
    // Tiling changes geometry only. Reuse the same frame's rank by value.
    ['deskRanked(deskTileFrames(frames.map(f => f.address), vw, vh).map(t => DeskFrame(t, z=deskZOf(frames, t.address))))',
     'frames.map((f, i) => DeskFrame(deskTileFrame(f.address, i, frames.length, vw, vh), z=f.z))'],
    ['members Autoradio',`use ReaderDoc, SettingsAck from "./choir-types.contract"
use TextureBlocks from "./texture-blocks.contract"
use ScnView, V4View from "./texture-block-views.contract"
shape SavedDesktop
  generation: number
  frames: DeskFrame[]
  focus: string
  minimized: string[]
  maximized: string
  maxSaved: DeskFrame[]

members Autoradio`],
    ['  task deskSync when deskOn key=`',readFileSync(join(import.meta.dir,'desktop.txt'),'utf8')+
      '  task deskSync when deskOn and deskSaved.generation >= 0 and deskSaved.generation == deskGeneration key=`${deskSaved.generation}|'],
    ['  action deskReconcileNow',`  action deskReconcileNow
    if deskOn and deskRestored != deskSaved.generation
      deskTiled = false
      deskMinimized = []
      deskMaxAddr = ""
      deskMaxSaved = []
      deskDragAddr = ""
      deskRestored = deskSaved.generation
      let base = deskReconcileFrames(deskSaved.frames, deskOpenAddrs, vp.width, vp.height)
      let mins = deskSaved.minimized.filter(a => deskOpenAddrs.includes(a) and a != pg.top)
      let maxAddr = deskSaved.maximized != "" and deskOpenAddrs.includes(deskSaved.maximized) and mins.includes(deskSaved.maximized) == false ? deskSaved.maximized : ""
      let savedMax = maxAddr != "" ? deskSaved.maxSaved.filter(f => f.address == maxAddr) : []
      let want = deskOpenAddrs.includes(pg.top) ? pg.top : (deskOpenAddrs.includes(deskSaved.focus) ? deskSaved.focus : deskTopAddress(base))
      let raised = want != "" and deskTopAddress(base) != want ? deskRaiseFrames(base, want) : base
      let filled = maxAddr != "" ? deskFilledFrames(raised, maxAddr, vp.width, vp.height) : raised
      let frames = want != "" and deskTopAddress(filled) != want ? deskRaiseFrames(filled, want) : filled
      deskFloatFrames = raised
      deskMinimized = mins
      deskMaxAddr = maxAddr
      deskMaxSaved = savedMax
      deskFrames = frames
      deskFocusAddr = want
      deskTopSeen = pg.top
    else
      deskReconcileExisting()
  action deskReconcileExisting`],
    ['      deskFrames = []','      deskRestored = -1\n      deskFrames = []'],
  ]);
  rewrite('app.contract',[['    rdocs\n','    rdocs\n    visualAddress\n    visualDoc\n    visualTyped\n    visualV4\n    visualScn\n']]);
  rewrite('members-reader.contract', [['[rdoc].concat(rdocs).map(d => d.cites','[rdoc, visualDoc].concat(rdocs).map(d => d.cites']]);
  wireVisualBlocks(target);
  rewrite('pages.contract',[
    ['    rdocs: ReaderDoc[]','    rdocs: ReaderDoc[]\n    visualAddress: string\n    visualDoc: ReaderDoc'],
    ['        RadioPage(address=address, title=title)',`        if inWindow and visualAddress != "" and visualDoc.address == visualAddress and visualDoc.status == "ready"
          ReaderPage(address=visualAddress, title=title, doc=visualDoc, paneW=paneW)
        else
          RadioPage(address=address, title=title)`],
  ]);
}

// The ordinary reader binds its typed projections to pg.top. Playback must
// never replace those bindings or change which document the user is editing.
export function wireVisualBlocks(target:string) {
  const path=join(target,'texture-block-views.contract');
  const src=readFileSync(path,'utf8')
    .replaceAll('    rv4: V4View','    rv4: V4View\n    visualV4: V4View\n    visualAddress: string')
    .replace('    rscn: ScnView','    rscn: ScnView\n    visualScn: ScnView\n    visualAddress: string')
    .replace('    rtyped: TextureBlocks','    rtyped: TextureBlocks\n    visualTyped: TextureBlocks')
    .replace('  derive found = live and rtyped.id == address ? rtyped.blocks.filter(t => t.id == b.id) : []',
      '  derive found = live and rtyped.id == address ? rtyped.blocks.filter(t => t.id == b.id) : (address == visualAddress and visualTyped.id == address ? visualTyped.blocks.filter(t => t.id == b.id) : [])')
    .replace('live and rv4.activeBlocks.includes(b.id)','live ? rv4.activeBlocks.includes(b.id) : (address == visualAddress and visualV4.activeBlocks.includes(b.id))')
    .replaceAll('derive views = live ? rv4.', 'derive views = live or address == visualAddress ? (live ? rv4 : visualV4).')
    .replaceAll('live ? rscn.', 'live or address == visualAddress ? (live ? rscn : visualScn).');
  writeFileSync(path,src);
}
