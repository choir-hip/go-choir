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

## Later front at 11:47 UTC

The next 100-row page had 27 unseen publication IDs after excluding
paper2333 and paper28-1055. The forecast failed. Computing TF-IDF on
just those 27 yielded zero pairs at 0.30 or 0.45. This leaves cross-window
repeats untested. As an exploratory follow-up, recompute on all 100 and
retain pairs involving at least one new ID. Two reached 0.20.

| Zero-based rows | Cosine | Related rank forward / reverse | Source evidence and editorial treatment |
|---|---:|---|---|
|2,61|0.2912|1 / 2|Hasina's stated intention to try again adds a development to the denied crossing. Consider a revision and preserve the new claim.|
|5,88|0.2592|4 / 1|Both headlines describe Cuba condemning the attack. The first cites the embassy and ambassador in Brazil, the second the communications ministry. Preserve attribution and distinct reactions.|

All four pinned resolves matched the requested permalink. Neither pair
shared an exact reference URL, transclusion content hash or source entity
target ID. All four related responses were non-partial and named semantic
similarity. These are read-time neighbors. Neither pair establishes an
erroneous opening. The second illustrates why ranking may group related
coverage while keeping the stories separately addressable.

Retained locally under paper28-1147. Hashes of the page, pinned resolves
and related results follow. The page0 and resolve comparison recipes
above also apply here with the later directory and these row numbers.

```
9a0654c87779d2a25716d9c5a1a78af8e46160cf74aaf486e6c292a551498b38  page0
be55b4fe04c20c7c19ef1ac4b0b3244fa6ee63a7631a38b6af2b6cc17d70ca57  resolve2.json
122b724485eeadec0f28116fb16a1121d49e6d5c14f33b3e3cdda30304f15973  resolve5.json
83417a2b1c686db6e48ec4f2ae516eb3f3045a5c3066ca28a348d46defcf815e  resolve61.json
89293e2ac5e16a25dad4979347dcc420f02a274f0294e9442a28308f3c0e312d  resolve88.json
ea545759d3dbee88d005c6cf94b4fea9be9ce6e1bfe3919c58022e94fc8a78e1  related2.json
acb1c2b28cceac4e422f8d80bedebf0aefc4f315be3c32822b542303f6177052  related5.json
ac3b251f9cd985bc5dcc6ac36827ac122ae487408b4bf8d4973a186f6fee5646  related61.json
b8ce5a101e271ddc2675345725439b9a6ac5c171597f4c062726c27a338d4af9  related88.json
```

## December 28, 12:32 UTC, forward sample with older neighbors

The first 15 of 100 public rows had publication IDs absent from paper2333,
paper28-1055 and paper28-1147. No title/dek pair involving these rows reached
0.30 within the new page. Querying related by bare route with limit 5 for
each new row yielded 15 non-partial replies and 34 links marked source
across ten rows. None of those source-linked IDs was on this page.
These are retrieval observations. Shared evidence alone cannot decide
whether the event, its verification or the editorial scope changed.

| Row | Subject | Source links | Hours since newest linked source story | Reading |
|---|---|---:|---:|---|
| 4 | Infineon and Resonac 200 mm agreement | 4 | 15.5 | Likely repeat |
| 5 | Micron $25 billion Marcy packaging plant | 1 | 159.8 | Likely repeat outside 72 hours |
| 6 | Amkor test facility | 3 | 15.5 | Investigate $266M vs $190M before consolidation |
| 7 | Sivers laser order | 2 | 15.5 | Same order, check the ramp caveat |
| 9 | NoMIS 6.5 kV devices | 1 | 82.7 | Likely repeat outside 72 hours |
| 10 | Vodafone Athens antenna trial | 4 | 33.6 | Check reported speed change |
| 11 | PJM capacity gap | 5 | 33.6 | Compare reporting periods and changed estimates |
| 12 | Western Australia campuses | 5 | 20.7 | Two campuses vs one, preserve scope |
| 13 | CoreWeave Mississippi facility | 4 | 33.6 | Likely repeat |
| 14 | Saudi temporary data center power | 5 | 20.6 | Compare contracts and parties |

Use updated_at for both rows. In each case at least 85 intervening rows
on this page were newer than the newest source neighbor. They are public
publications, not the exact set of eligible story documents at opening.
The 60-opening limit and 72-hour horizon make this a candidate-recall
test. Only the original packed choices and opening decisions could settle
the cause. Do not tune the lexical cutoff or merge on shared sources.

Reproduce from the retained public snapshots in ~/.local/share/choir/observations.

```
# paper28-1232
b3183db745dc23ea4261ca44b3d8b989444c33dacda393abfbb51cea078f247e page0
37027221d42f251308021964c2393f896c532311b4fd7410a4e19f72f98dd6ff related0.json
5445a760800a3faada6a3f04306a0ccb3e6e64eb8929825099d24eafd90767ad related1.json
57587179dd08b11003cfe18b4b2da919ad053404233222fe7942fd075b9ac09a related10.json
aa19f122fa61fa886718069ad0943c39143cef23a3623a99de19445d8b5b6ea3 related11.json
712e6f2af3c6d81aa1b1d798a484227b436e9933f8672229e40dfddce14cdcbe related12.json
ceeefbf94529cff347e5eecbdc8ccbc2899a90295dc5ea413c6bbc92584741ad related13.json
857da1c45d642ca7b8c36b4b73eb767e13c9b7c42f0d76086276cebfcdad8287 related14.json
2dcbf09bcea079b7183c2329ebf935fb1c1759caac610480fcdb0761dfb641da related2.json
2289007515aa264711efd92af870e4125f442aac9ba7ced15bb5f9e8bdac93e4 related3.json
b34aa4e4af0ae802ebc63d129bf777b35e90725fb4a69af03fafdc3e141a44b1 related4.json
8188fda94e0ac1a30222de79df800b09b089c8074dd7e99c1b2107f51f8478d4 related5.json
eb88296d6d82761f61feb832b98545653c02da453bfb4b0e2c2034152dfd157d related6.json
6d34626396e16df78a631b54e91d5072c9c197620c1bd5ae297785b4cb4830a2 related7.json
dea2e11363a506d07f1c14da8d62f7293e16f8711bd43ce1cafd26d0f7af9cee related8.json
185ba1e637225b5e02ce8e293c4c8910ea1bc6897fca43d3f07bf15a84a0b4bc related9.json
```

## Cross-window check, December 28 at 13:31 UTC

[Replay](front-cross-window-20261228.py.txt) and [results](front-cross-window-20261228.log).
Run the file with python3 -I from the root using the retained local public
observations. The log lists newest zero-based rank, comparison sample and
rank, cosine, cited external URL counts and exact intersection size.
It includes hashes of the front and the 38 responses fetched by permalink
from /api/platform/publications/resolve?route=… after candidate selection.
The raw responses are local only. The script rejects a different revision.

Across 1399 distinct publications, 57 of 100 on the latest page were
unseen. Two of the 57 matched each other and 15 had peers only outside
the page at 0.30 with IDF fixed across the union. Those 15 yielded 21
cross-window pairs. Nine pairs involving five new IDs shared at least
one exact cited URL. Multiple older versions of the Bundestag story
account for four of these pairs. They are distinct publication IDs.
These are candidates for review, not a count of duplicate incidents.

| New rank | Interpretation from title, dek and external citations |
| --- | --- |
| 15, 59 | Both citations match an older story for each. Keep the location-data proposal separate from the restricted launch of the wallet. |
| 45, 56 | Repeat candidates for the German IP retention vote and the return of the Brazilian player. Check whether the return adds a development after the exchange. |
| 31 and 46 | Same AU official and appeal on Sudan and Ethiopia. Zero common URLs despite 0.642 similarity. Test independently sourced accounts. |
| 43, 13, 26 | Check Mistral sandbox dates, the Anacron discovery and temple shooting for additional facts. No exact URLs shared with their comparison rows. |
| 58, 18 | Preserve changed firefighter toll and election stage. A later death or confirmed result matters. |
| 0, 4 | Different hockey opponents and daily military estimates. Keep separate even with similar wording. |
| 12, 51 | Negotiation conditions and response to a message, or a leader's statement and a government condemnation, may be different developments. |

Test a union of retrieval methods with editorial decisions downstream.
The comparisons cannot establish what the router saw. The four samples
cover only selected times and the threshold misses some paraphrases.
