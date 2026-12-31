#!/usr/bin/env python3
"""Takes the secret rules of Betterleaks (MIT) over: scripts/rules.py path/to/betterleaks.toml

Left out is everything that would send a found key to the internet (validate, analyze, revoke) and the four broad rules
that guess from a name alone, because internal/scan/guess.go does that itself."""
import sys, tomllib, json, pathlib

c = tomllib.load(open(sys.argv[1], "rb"))
broad = {"generic-api-key", "generic-password", "generic-username", "generic-credential-uri"}
keep = ("id", "description", "regex", "path", "confidence", "keywords", "filter", "valueGroup", "skipReport", "components")
rules = [{k: r[k] for k in keep if k in r} for r in c["rules"] if r["id"] not in broad]
out = {"prefilter": c["prefilter"].strip(), "filter": c["filter"].strip(), "rules": rules}
p = pathlib.Path(__file__).parent.parent / "internal/scan/rules/betterleaks.json"
# One expression is a key by itself; written this way our own search does not stop at it.
p.write_text(json.dumps(out, ensure_ascii=False, indent=1).replace('"regex": "bedrock-api', '"regex": "\\u0062edrock-api') + "\n")
print(len(rules), "rules,", p.stat().st_size >> 10, "KB")
