#!/usr/bin/env python3
"""Compare an Everglow Launcher.exe with what internal/online relies on.

Usage: python3 tools/check_launcher.py "path/to/Everglow Launcher.exe"

Standard library only. It reads the file and never runs it. A clean result
means the expected strings are still there, not that behavior is unchanged.
"""
import hashlib
import pathlib
import re
import sys

repo = pathlib.Path(__file__).resolve().parent.parent
code = (repo / "internal/online/manifest.go").read_text(encoding="utf-8")
ours = re.search(r'keyModulus = "([^"]+)"', code).group(1)

if len(sys.argv) != 2:
    sys.exit(__doc__)
data = pathlib.Path(sys.argv[1]).read_bytes()
# .NET string literals are UTF-16LE. Decoding from both offsets finds either alignment.
text = data.decode("utf-16-le", "ignore") + data[1:].decode("utf-16-le", "ignore")

print("sha256:", hashlib.sha256(data).hexdigest())
problems = 0
keys = set(re.findall(r"<RSAKeyValue><Modulus>([A-Za-z0-9+/=]+)</Modulus><Exponent>AQAB</Exponent>", text))
if ours in keys:
    print("signing key: unchanged")
else:
    problems += 1
    print("signing key: DIFFERENT or not found")
for key in keys - {ours}:
    print("  other key in this file:", key)

for needle in ["/manifest.json", "/files/", "EGD1", ".everglow-updates/", "hashes.json",
               "installed.json", "transaction.json", "updates.everglow-wow.com"]:
    found = needle in text
    problems += not found
    print("%-26s %s" % (needle, "present" if found else "NOT FOUND"))
sys.exit(1 if problems else 0)
