// Keep the same published documents and link parsing as the current site.
// Bundle text only, so opening a policy never needs a personal computer.
import {readFileSync,appendFileSync} from 'node:fs'
import {parseLegalMarkdown} from '../../frontend/src/lib/legal-markdown.js'
const documents={}
for(const [name,file] of Object.entries({privacy:'privacy-policy',terms:'terms-of-service',support:'support',contact:'contact'})){
  const source=readFileSync(new URL('../../frontend/public/legal/'+file+'.md',import.meta.url),'utf8')
  documents[name]=parseLegalMarkdown(source).map(block=>({
    kind:block.type,
    runs:block.segments.map(part=>part.kind==='link'?{text:part.label,href:part.href}:{text:part.text,href:''})
  }))
  if(documents[name][0]?.kind!=='h1')throw Error('Missing public document '+name)
}
appendFileSync(process.argv[2],`
type PolicyLine={kind:string,runs:{text:string,href:string}[]}
const policies:Record<string,PolicyLine[]>=${JSON.stringify(documents)}
export function publicPolicy(name:string):PolicyLine[]{
  if(name==='privacy')return policies.privacy
  if(name==='terms')return policies.terms
  if(name==='support')return policies.support
  if(name==='contact')return policies.contact
  return []
}
`)
