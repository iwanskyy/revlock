"""Builds the worker "revlock-landing", which shows the page made by build.py at revlock.app/ and /pl, in front of the main one.
Usage: python3 cloud/landing/deploy.py OUT.js     writes the worker, uploads nothing"""
import base64, gzip, hashlib, json, pathlib, re, sys
from build import pages
here = pathlib.Path(__file__).parent
data = {}
for path, b in pages().items():
    scripts = re.findall(rb"<script>(.*?)</script>", b, re.S)
    assert len(scripts) == 1, "the policy of the page allows exactly one script of its own"
    data[path] = [base64.b64encode(gzip.compress(b, 9, mtime=0)).decode(), base64.b64encode(hashlib.sha256(scripts[0]).digest()).decode(), hashlib.sha256(b).hexdigest()[:24]]
pathlib.Path(sys.argv[1]).write_text("const data=" + json.dumps(data) + ";" + (here / "worker.js").read_text())
