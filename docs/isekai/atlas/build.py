#!/usr/bin/env python3
"""Build the static viewer from the public canon, without touching either source file."""
import argparse, hashlib, json, re
from pathlib import Path
p=argparse.ArgumentParser()
p.add_argument('--output', default='dist/index.html', type=Path)
ns=p.parse_args()
here=Path(__file__).resolve().parent
source=here.parent/'異世界冒険者_WORLD_大陸地図v2.0_統合仕様.html'
raw=source.read_bytes()
expected=[
  '4974b71474d4ad7f9f694cfc703732095515c814bb5dd0924a6f48c23e1eef11',
  '907164614bac63b43246ffc6c33c653fc8215447f1e1da0c61729d1e2f50a072'
]
from base64 import b64decode
maps=re.findall(r'<img\b[^>]+src="(data:image/(?:png|webp);base64,[A-Za-z0-9+/=]+)"',raw.decode())
if len(maps)!=2 or [hashlib.sha256(b64decode(x.split(',',1)[1],validate=True)).hexdigest() for x in maps]!=expected:
    raise SystemExit('Map bytes changed: update the reviewed catalogue and its provenance together.')
d=json.loads((here/'data.json').read_text(encoding='utf-8'))
assert not any(k in json.dumps(d,ensure_ascii=False) for k in ['libfile','chatgpt.com','data:image'])
assert len(d['markers'])==37 and len(d['paths'])==13
assert all(m[0] in d['data'] and 0<=m[1]<=1448 and 0<=m[2]<=1086 for m in d['markers'])
assert all(k in d['data'] for v in d['data'].values() for k in v['rel'])
d['maps']=maps
encoded=json.dumps(d,ensure_ascii=False,separators=(',',':')).replace('<','\\u003c')
template=(here/'template.html').read_text(encoding='utf-8').replace('<a href="#town">町の人物</a>','')
assert template.count('/*ATLAS_DATA*/')==1
ns.output.parent.mkdir(parents=True,exist_ok=True)
ns.output.write_text(template.replace('/*ATLAS_DATA*/',encoded),encoding='utf-8')
