import pathlib, os, json,re,subprocess
p=pathlib.Path(os.environ["F"])
source=(p/"app.contract").read_text()
s=source[:source.index('source changes')] + source[source.index('fn score'):]
s=s[:s.index('  resource event')] + '''  resource snapshot = exactSurface("paper") as shape Snapshot
  derive observed = snapshot.cutoff
  derive ids = ordered.map(r => r.publication)
  derive versions = ordered.map(r => r.revision)
''' + s[s.index('  derive ordered'):]
pathlib.Path("desk.contract").write_text(s)
for n,case in enumerate((p/'app.test.contract').read_text().split('test "')[1:]):
 rows=[json.loads(raw) for raw in re.findall(r'at \d+ (\{.*?\]\})',case)]
 wants=re.findall('expect text "order" == "([^"]*)"',case)
 assert rows and len(rows)==len(wants),(n,len(rows),wants)
 proc=subprocess.run([os.environ['X']+'/target/choir-rank/debug/choir-rank'],input=''.join(json.dumps(row)+'\n' for row in rows),text=True,capture_output=True)
 assert proc.returncode==0,proc.stderr[:650]
 assert proc.stdout.splitlines()==wants,(proc.stdout,wants)
 print(n,len(rows),"snapshots matched")
