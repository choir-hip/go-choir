import {expect,test} from 'bun:test'
import {execFileSync} from 'node:child_process'
import {mkdtempSync,readFileSync,rmSync} from 'node:fs'
import {tmpdir} from 'node:os'
import {join} from 'node:path'

test('native App draws the same measured coats with a literal SVG viewport',async()=>{
  const tmp=mkdtempSync(join(tmpdir(),'shared-field-'))
  try {
    const stage=async (target:string)=>{
      const dir=join(tmp,target)
      execFileSync('bash',[join(import.meta.dir,'stage-app.sh'),dir,target])
      return {source:readFileSync(join(dir,'app.contract'),'utf8'),app:target==='web'?await import('./app.ts'):await import(join(dir,'app.ts'))}
    }
    const web=await stage('web'), host=await stage('host')
    const ornament=(s:string)=>s.slice(s.indexOf("testId=\"radio-axis-prev\""),s.indexOf("testId=\"radio-axis-next\""))
    const shapes=(s:string)=>ornament(s).match(/(?:path d="[^"]+"|circle cx=\d+ cy=\d+ r=[.\d]+)/g)
    expect(shapes(web.source)).toHaveLength(10)
    expect(shapes(host.source)).toEqual(shapes(web.source))
    const moves=(s:string)=>ornament(s).match(/(?:scale|translate)=.* transition=.*Return\)/g)
    expect(moves(web.source)).toHaveLength(5)
    const size=ornament(web.source).match(/viewBox="0 0 72 20" width=(\(.+?\)) height=20/)![1]
    expect(ornament(host.source)).toContain('overflow="clip" width='+size)
    expect(moves(host.source)).toEqual(moves(web.source)!.map(move=>
      move.replace(/wingLeft|wingRight/,wing=>wing+' * '+size+' / 72')))
    expect(ornament(host.source)).not.toMatch(/(?:path|circle) .*transition=/)
    expect(web.source.match(/viewBox=bounds.view/g)).toHaveLength(2)
    expect(readFileSync(join(tmp,'host/app.ts'),'utf8')).not.toContain('export function previousRevision(')
    expect(host.source).not.toContain('viewBox=bounds.view')
    expect(host.source.match(/for coat in layers key=coat.id:\n +svg .*viewBox="0 0 4096 4096".*opacity=/g)).toHaveLength(2)
    expect(host.source).toMatch(/for coat in lights.filter.*\n +svg .*opacity=\(active \? coat.alpha : coat.quiet\)/)
    for(const [seed,w,h] of [['paper-row',357,187],['on-air',711,397],['bar',1023,93],['launcher-layer',321,563]] as const){
      const args=[seed,w,h,'#151515','#eeeeee;#eeeeee;#ffeeaa;#ff00aa;#ffffff;#aaaaaa;#990000',false,'#221122']
      const a=web.app.fieldLayers(...args),b=host.app.fieldLayers(...args)
      expect(a.length).toBeGreaterThan(1)
      expect(b.map((c:any)=>({...c,d:''}))).toEqual(a.map((c:any)=>({...c,d:''})))
      for(const [i,c] of a.entries()){
        const dims=c.view.split(' ').slice(2).map(Number)
        const points=(d:string)=>d.slice(1,-1).split(/[l ]/).map(Number)
        const out=points(b[i].d),input=points(c.d)
        expect(out.length).toBe(input.length)
        const error=[0,0]
        let worst=0
        input.forEach((v:number,j:number)=>{
          const axis=j%2
          error[axis]+=out[j]*dims[axis]/4096-v
          worst=Math.max(worst,Math.abs(error[axis]))
        })
        expect(worst).toBeLessThan(0.01)
      }
    }
    const viewers=await import(join(tmp,'host/upload-host.ts'))
    for(const name of ['presentImage','presentPdf','presentMedia'])expect(()=>viewers[name]('test',new Uint8Array(),'')).toThrow()
  }finally{rmSync(tmp,{recursive:true,force:true})}
})
