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

## What the public related-story service found

Exploratory follow-up at 11:00 UTC, after seeing the titles. Requested
/api/platform/publications/related with each original bare route and limit=5.
Matched links by publication_id. All five responses were non-partial.

| From → to (page0 positions) | Link position | Reason |
|---|---:|---|
|11 → 94 and 94 → 11|1 each|semantic|
|14 → 20 and 20 → 14|1 each|semantic|
|20 → 32|4|semantic|
|6 → 77|absent from five|unknown|

Both likely repeats were discoverable in both directions at read time.
Every matched link reported zero shared events, sources, citers and entities.
The service found the Russian reaction to the strike too. Do not use a
semantic link alone to merge. The publication decision could have preceded
these results. Check the earlier publication's visibility, candidate list
and disposition at write time before attributing a cause to BM25 or vectors.

Local observation hashes (paper28-1055):

```
b301930b54f0fde4a903e69ce0077681e524a9c5f05a0ef2b2a63d279ca75cdb  related11.json
3fbe3a56d65b005b1371ca01663b3d48c3740f1201f627f2c03ec1b11710cb5e  related14.json
3b5cf23f4ce52c6a3bdca07b9f1c419cfbf5d60e96c72a028c396591bc015d1c  related20.json
d542e56e2c14f325d9feeeb1eddb0b3d82dbf6518c996b87ef547e2df54eb35c  related6.json
d19dceff0e65099243674b5f16bd082c563ed4b6c12db947c5f94bc7f04d8cc5  related94.json
```

## Pinned reference check, 11:08 UTC

Resolved each page0 permalink using the public resolve API. All seven
permalinks and revisions matched. The two Havana announcement routes also
match the revisions in both related responses (7 and 2).

| Positions | Exact external URLs in common | Nonempty transclusion hashes in common | Source entity target IDs in common |
|---|---:|---:|---:|
|11,94|0|0|0|
|14,20|1|4|1|
|20,32|0|0|0|
|6,77|0|0|0|

The only shared URL for 14 and 20 is a BBC rolling page under /news/live/.
The live-path exclusion in internal/platform/publication_related.go
(isLivePageURL and the g.live checks) is consistent with the reported zero.
Keep it. A rolling page can cover many developments. Four matching passage
hashes warrant checking which claim each passage supports. For the German
export figure even passage equality misses the likely repeat. Include both
cases alongside the stable-URL Linux examples when evaluating retrieval.
Do not infer equivalence or automatically merge from any of these signals.

Replay on locally retained resolve responses:

```sh
python3 - <<'PY'
import pathlib,json
d=pathlib.Path.home()/'.local/share/choir/observations/paper28-1055'
def get(i):
 j=json.loads((d/f'resolve{i}.json').read_bytes())
 return ({r['url'] for r in j['references'] if r.get('url')},{r['content_hash'] for r in j['transclusions'] if r.get('content_hash')},{r['target_id'] for r in j['source_entities'] if r.get('target_id')})
for a,b in [(11,94),(14,20),(20,32),(6,77)]:
 print(a,b,[(len(x),len(y),len(x&y)) for x,y in zip(get(a),get(b))])
PY
```
