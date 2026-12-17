import json

# Does the token walk of internal/catalog stay inside a token that carries an escaped quote or an
# escaped backslash, and does a NUL escape survive such a token? Asked of CPython first.
CASES = [
    ("quote-then-nul", '{"q":"a\\"b\\u0000c","s":"\\ud800"}'),
    ("trailing-backslash", '{"t":"x\\\\","s":"\\ud800"}'),
    ("quote-only-close", '{"a":"\\"}","b":"\\udc00"}'),
]

for name, text in CASES:
    try:
        print("OK    ", name, ascii(json.loads(text)))
    except Exception as exc:  # noqa: BLE001
        print("RAISE ", name, type(exc).__name__, ascii(str(exc)))

print("DONE")
