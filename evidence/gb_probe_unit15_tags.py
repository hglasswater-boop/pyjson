import sys, json
sys.path.insert(0, r"D:\code\github_backup\src")

CASES = [
    ("upper-u-escape", '{"a":"\\U0000","b":"\\ud800"}'),
    ("raw-nul-in-string", '{"a":"\x00","b":"\\ud800"}'),
    ("raw-control-in-string", '{"a":"\x01","b":"\\ud800"}'),
    ("escaped-marker-text", '{"literal":"\\u0000\\u0067b:su:d800\\u0000","real":"\\ud800"}'),
    ("tag-spelled-by-hand", '{"tag":"\\u0000Sd800","tail":"\\u0000N","s":"\\udc00"}'),
    ("escaped-backslash", '{"escaped":"\\\\u0000Sd800","s":"\\ud800"}'),
    ("marker-as-key", '{"\\u0000gb:su:d800\\u0000":1,"b":"\\ud800"}'),
    ("nf-marker-as-text", '{"marker":"\\u0000gb:nf:0\\u0000","n":-Infinity,"s":"\\ud800"}'),
    ("many-nul-and-surrogates", '{"p":"' + "\\u0000" * 512 + '","h":"' + "\\ud800" * 64 + '"}'),
]

for name, text in CASES:
    try:
        value = json.loads(text)
    except Exception as exc:  # noqa: BLE001
        print("RAISE ", name, type(exc).__name__, ascii(str(exc)))
        continue
    if isinstance(value, dict):
        out = {}
        for key, item in value.items():
            out[ascii(key)] = (ascii(item) if isinstance(item, str) else repr(item))
        print("OK    ", name, ascii(out)[:300])
        for key, item in value.items():
            if isinstance(item, str):
                print("      lens", ascii(key), len(item), item.count("\x00"), item.count("\ud800"))
    else:
        print("OK    ", name, ascii(value)[:120])

print("DONE")
