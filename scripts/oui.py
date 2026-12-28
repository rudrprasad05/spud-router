#!/usr/bin/env python3
"""Rebuild internal/oui/oui.txt.gz from an IEEE oui.txt (first argument, or the hwdata copy)."""
import gzip, re, sys

src = sys.argv[1] if len(sys.argv) > 1 else "/usr/share/hwdata/oui.txt"
SUFFIX = r"[,.]? *(Co\.?,? ?Ltd\.?|Inc\.?|Corporation|Corp\.?|Limited|LTD\.?|GmbH|LLC|CO\.,? ?LTD\.?|Technologies|Technology)\b\.?"
seen = {}
for line in open(src, encoding="utf-8", errors="replace"):
    m = re.match(r"^([0-9A-F]{6})\s+\(base 16\)\s+(.+)$", line.strip())
    if m:
        name = re.sub(SUFFIX, "", m[2], flags=re.I).strip(" ,.") or m[2]
        seen[m[1].lower()] = name[:32]
text = "\n".join(k + v for k, v in sorted(seen.items()))
open("internal/oui/oui.txt.gz", "wb").write(gzip.compress(text.encode(), 9, mtime=0))
print(len(seen), "vendors")
