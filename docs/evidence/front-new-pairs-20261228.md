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
