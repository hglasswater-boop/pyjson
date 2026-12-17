"""Facts for round 2 of the task-control unit, measured on the application's own interpreter.

Every answer is printed through ascii() so the console (cp932) can carry it: an unpaired surrogate
cannot be encoded there, and what web.py needs is the spelling repr gives, not the raw character.

Nothing here changes a file the application reads.
"""

import json
import os
import pathlib
import sys
import tempfile

print("interpreter", sys.version.split()[0], sys.platform, "winver", sys.getwindowsversion()[:3])


def show(label, value):
    print(label, ascii(value))


# str() and repr() of decoded containers: the member order the reader keeps must survive.
doc = json.loads('{"b": 1, "a": 2}')
show("str of a decoded object:", str(doc))
show("repr of a decoded object:", repr(doc))

nested = json.loads('{"x": {"z": 1, "m": 2}, "y": ["p", "q"]}')
show("str of nested containers:", str(nested))

# A text holding one unpaired surrogate: how many items list() gives, and how repr spells it.
surr = json.loads('"a\\ud800b"')
show("chars of a lone-surrogate text:", len(surr))
show("code points:", [hex(ord(c)) for c in surr])
show("list() of it:", list(surr))
show("repr of it:", repr(surr))
show("str of it equal to itself:", str(surr) == surr)
show("repr of an object holding it:", repr({"k": surr}))
show("repr of a list holding it:", repr([surr]))
show("str of a list holding it:", str([surr]))
show("sorted of a list holding it:", sorted([surr]))
show("json.dumps of it (ensure_ascii):", json.dumps(surr))

# Two different unpaired surrogates as member names: distinct after the reader.
two = json.loads('{"\\ud800": 1, "\\ud801": 2}')
show("keys of two surrogate names:", list(two))
show("count of keys:", len(two))

# Numeric literals whose value leaves the double range, and their truthiness.
for token in ("1e400", "-1e400", "1e-5000", "-1e-5000", "NaN", "Infinity"):
    value = json.loads(token)
    print("token", token, "value", ascii(repr(value)), "bool", bool(value), "str", ascii(str(value)))

# A falsy zero object has no .get, so the view raises where the reference raises.
try:
    json.loads("1e-5000").get("approved_deletions", [])
    print(".get of 1e-5000 answered")
except Exception as exc:
    print(".get of 1e-5000 raises", type(exc).__name__, ascii(str(exc)))
try:
    print(".get of NaN is fine:", json.loads("NaN").get("phase") is None)
except Exception as exc:
    print(".get of NaN raises", type(exc).__name__)

# Which whitespace CPython's json skips around members.
for name, ch in (("vertical tab", "\x0b"), ("form feed", "\x0c"), ("non-breaking space", "\u00a0")):
    try:
        print("whitespace", name, "accepted", json.loads('{%s"a":%s1}' % (ch, ch)))
    except Exception as exc:
        print("whitespace", name, "refused", type(exc).__name__)

# pathlib.Path.exists over the failures a cache folder can give.
root = pathlib.Path(tempfile.mkdtemp(prefix="gb-u17b-"))
(a_file := root / "a.json").write_text('{"phase":"x"}')

under = pathlib.Path(str(a_file) + "/sub")
show("exists under a plain file:", under.exists())
try:
    print("glob under a plain file:", list(under.glob("*.json")))
except Exception as exc:
    print("glob under a plain file raises", type(exc).__name__, ascii(str(exc)))

locked = root / "locked"
locked.mkdir()
(locked / "c.json").write_text('{"phase":"x"}')
os.chmod(locked, 0o000)
try:
    show("exists inside a mode-000 folder:", (locked / "c.json").exists())
except Exception as exc:
    print("exists inside a mode-000 folder raises", type(exc).__name__, ascii(str(exc)))
try:
    print("glob inside a mode-000 folder:", [p.name for p in locked.glob("*.json")])
except Exception as exc:
    print("glob inside a mode-000 folder raises", type(exc).__name__, ascii(str(exc)))
try:
    with open(locked / "c.json", "r", encoding="utf-8") as stream:
        print("open inside a mode-000 folder read", len(stream.read()))
except Exception as exc:
    print("open inside a mode-000 folder raises", type(exc).__name__, ascii(str(exc)))
os.chmod(locked, 0o755)

missing = root / "no-such-folder"
show("exists of a missing folder:", missing.exists())
print("glob of a missing folder:", list(missing.glob("*.json")))

# An error on the open itself (not a missing name): what exists() would have said.
a_dir = root / "adir"
a_dir.mkdir()
try:
    with open(a_dir, "r", encoding="utf-8") as stream:
        print("open of a folder read", len(stream.read()))
except Exception as exc:
    print("open of a folder raises", type(exc).__name__, ascii(str(exc)))
show("exists of a folder:", a_dir.exists())
