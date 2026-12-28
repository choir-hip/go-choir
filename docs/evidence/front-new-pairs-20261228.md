# Fresh public front, December 28 at 10:55 UTC

Public GET /api/platform/publications/front?limit=100 returned page0 with SHA-256
c76bfd63acdf924eb49488c86e960642f08c93ae7ca53ef9538dc12686c6047a.
No publication IDs overlapped the earlier 1,200. Events can still overlap.
Ten pairs reached 0.30, four reached 0.45. Zero-based positions below.

| Positions | Cosine | Editorial reading of title and dek |
|---|---:|---|
|20,32|0.5426|Strike announcement and Russian reaction. Keep distinct.|
|14,20|0.4659|Likely repeat of the same Havana strike announcement. Check source and verification changes.|
|6,77|0.4629|Russia and Iran issue separate responses. Keep distinct.|
|11,94|0.4580|Likely repeat. Both give €20.71 billion in German arms export approvals through December 3.|

Retrieval rank alone would merge separate actors before finding the clearest repeat.
Look for a shared action, actor and reporting period. Preserve changes in verification.
These are sample judgments without full evidence or publication decision traces.
Replay from retained local public observations at revision 3c78d7230:

```sh
python3 -I - <<'PY'
import runpy,pathlib
m=runpy.run_path("scripts/paper-front-clusters.py")
base=pathlib.Path.home()/'.local/share/choir/observations'
old={s['publication_id'] for s in m['load_pages'](base/'paper2333')}
rows=[s for s in m['load_pages'](base/'paper28-1055') if s['publication_id'] not in old]
p=m['similarity_pairs'](rows,0.30)
print(len(rows),len(p),sum(x>=.45 for x,i,j in p))
for x,i,j in p[:10]: print(round(x,4), rows[i]['_rank'],rows[j]['_rank'],rows[i]['title'], '|',rows[j]['title'])
PY
```
