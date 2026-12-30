# Two front editions from the scripted newsroom

Local evidence from offline replay of sports_geography.json at 1add4ffc72

Failure list before extraction. Reject a changed historical order, missing
revision, bare link substituted for a permalink, changed historical title,
or a lead inconsistent with the first row. A test comparing only routes
would miss the corrected score. A browser control reported by K26 opened
a later version when the resolver advanced between display and press.

Both four-story projections matched, including witness digests. The Lakers correction moves from second to first at the same bare route, changing from v1 to v2.

At 1add4ffc72 run from the repository root with Python 3 and Go. Compare stdout to
[k27-front-pair.json](k27-front-pair.json). The input is scripted development
material. The two independent runs truncate deliveries and retain the
scenario’s scripted inquiry definitions. This tests reproducibility, not
blindness to future information. The article body is the stable part under
test. Edition IDs and witness digests identify replay observations only.
There is no published front Texture ID, no live delivery and no four-scale
model forecast in this evidence.

```python
import json, subprocess
from pathlib import Path

path = Path("internal/newsroom/testdata/sports_geography.json")
scenario = json.loads(path.read_bytes())

def replay(data):
    return json.loads(subprocess.check_output(
        ["go", "run", "./cmd/choir-newsroom-replay", "-scenario", "/dev/stdin"],
        input=json.dumps(data).encode()))

def project(receipt, name):
    e, = [e for e in receipt["editions"] if e["id"] == name]
    rows = []
    for s in e["witness"]["stories"]:
        pub, = [p for p in receipt["publications"] if p["publication_id"] == s["publication_id"]]
        rev, = [r for r in pub["revisions"] if r["revision_id"] == s["revision_id"]]
        assert rev["revision_number"] == s["latest_revision"] > 0
        assert rev["title"] == s["title"] and rev["body"]
        assert s["route"]["permalink"] == s["route"]["bare"] + "/v" + str(s["latest_revision"])
        rows.append({k:s[k] for k in ("publication_id","revision_id","latest_revision",
                    "title","route","content_digest")} | {"part":"body","body":rev["body"]})
    assert [r["publication_id"] for r in rows] == e["stories"]
    assert rows[0]["publication_id"] == e["lead_publication_id"]
    return {"id":name,"clock":e["clock"],"witness_digest":e["witness"]["digest"],
            "lead":e["lead_publication_id"],"stories":rows}

full = replay(scenario)
pair = []
for name in ("edition-2","edition-3"):
    end, = [i+1 for i,b in enumerate(scenario["batches"]) if b.get("edition",{}).get("id")==name]
    early = project(replay(scenario | {"batches":scenario["batches"][:end]}), name)
    assert early == project(full,name)
    pair.append(early)
a,b = pair[0]["stories"][1],pair[1]["stories"][0]
assert a["publication_id"] == b["publication_id"] and a["route"]["bare"] == b["route"]["bare"]
assert (a["latest_revision"],b["latest_revision"]) == (1,2)
assert "112-108" in a["title"] and "112-110" in b["title"]
assert a["body"] != b["body"] and a["content_digest"] != b["content_digest"]
print(json.dumps({"scripted":True,"editions":pair},indent=2))
```


### Receipt v6 comparison on December 30

At 468cb89dd3 the same extraction matches every reader field of the
original pair. The projection head and resulting witness digest changed
for each edition. The new projection records prior reporting as context,
including on corrections. Counting every background reference as supporting
evidence would wrongly transfer corroboration. The frozen fixture above
remains the historical observation used by the client check.

A disposable Go overlay restoring only the earlier prior-citation block in
publication.go reproduced both original witness digests. Restoring only
the earlier one-millisecond forecast offset reproduced neither. No live
records changed. These are local scripted replay controls.

For receipt v6 replace the final print in the extraction with these checks.
The first assertion pins both new witnesses. The loop then compares the
full reader payload to the old pair, retaining revision and order checks.

```python
old = json.loads(Path("docs/evidence/k27-front-pair.json").read_bytes())["editions"]
assert [e["witness_digest"] for e in pair] == [
    "de8b2d053247994c486a6d65c43eb5a5691f9137a2282e4ade6262d8fc24cb41",
    "a54759d88cfdb0ff50389b11010836116c822a07247dd2a2c92fdbc8ae242e26",
]
assert len(old) == len(pair) == 2
for current, frozen in zip(pair, old):
    assert current == frozen | {"witness_digest": current["witness_digest"]}
```
