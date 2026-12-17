# pyjson: reading and spelling JSON as CPython does

Four questions a port of a Python application ends up asking in more than one place, answered once, with
the reference kept beside them:

| file | the question | the answer it follows |
| --- | --- | --- |
| `decode.go` | which documents does `json.loads` accept? | `NaN` / `Infinity` / `-Infinity` are literals `json.dumps` itself writes, so they decode to floats instead of failing. Numeric literals keep their text (`encoding/json`'s `Number`) so a later dump reproduces them byte for byte. An integer literal past `MaxIntegerDigits` is refused under the same condition CPython raises its `ValueError` on (the message here is this port's own wording). A `\u` escape holding half of a surrogate pair is refused unless the caller asked to hold those aside. Trailing content after a value is reported separately, because that is how `json.loads` refuses it. |
| `numbers.go` | what bytes does `json.dumps` write for a decoded number? | Python parses every number before writing it, so `1E+00` becomes `1.0`, `-0` becomes `0`, and `1e400` becomes `Infinity`. Integers keep their exact value with arbitrary precision. Shortest round-trip digits, exponential when `\|v\| >= 1e16` or `0 < \|v\| < 1e-4`, always a decimal point in fixed form. |
| `requestjson.go` | how does a request body read? | `request.get_json` goes through `json.loads`, which keeps a lone surrogate as one character. This is that reading: same refusals everywhere else, characters kept. |
| `decode.go` (`Repr` / `Str`) | what does a decoded value look like inside a message? | `repr()` for the containers and scalars a Python message interpolates: single quotes, `True` / `False` / `None`, dict members sorted, non-printable text escaped the way `str.isprintable()` decides (that question belongs to [pytext](https://github.com/hglasswater-boop/pytext)), and floats named `nan` / `inf` where `json.dumps` writes `NaN` / `Infinity`. |

Nothing here knows what a record, a request or a storage row is. A caller keeps those shapes and its own
wording on top of these rules, which is why this package names a document while a line-based reader names
the line number it stopped on.

## Two readings of one document

The difference between them is CPython's own, and choosing between them is the caller's job:

| entry | trailing content | a lone surrogate | for |
| --- | --- | --- | --- |
| `DecodeValue` | left alone (it reports the leading value) | refused | a caller that only wants the first value |
| `DecodeOne` | refused with `ErrExtraContent` | refused | a value that will be stored: Go's decoder would write U+FFFD there and index changed text without a word |
| `DecodeLeading` | reported as a flag, with no error of its own | refused | a reader that has to word trailing content as a failure of its own, including the position it read to |
| `DecodeOneKeepingLoneSurrogates` | refused | kept as one character, in both spellings: `\uXXXX` and the three octets CPython accepts under `surrogatepass` | a payload held in memory, exactly as CPython reads it |

Refusing such an escape is a documented deviation for the one case where the text would otherwise be
stored changed: Python keeps the character and fails later, when `sqlite3` encodes it for a column. A
caller that stores it answers at the point of writing, not here.

## Two spellings of one number

`NumberText` / `FloatRepr` write what `json.dumps` writes - the spelling a later load reads back - while
`Repr` writes what `repr()` shows. They agree on every finite value and part on three:

| value | `json.dumps`, this package's `FloatRepr` | `repr()`, this package's `Repr` |
| --- | --- | --- |
| NaN | `NaN` | `nan` |
| +inf | `Infinity` | `inf` |
| -inf | `-Infinity` | `-inf` |

Three places are wider than strict JSON on purpose, and each is written out where it is implemented
rather than left to be discovered:

- leading zeros (`"01"` normalizes to `1`) because an API may hand a value to `NumberText` before anything reads a document; a file written by `json.dumps` never contains them;
- the exponent read strips a `+` and then a `-`, so `1e+-2` passes the grammar check. Nothing keeps it: the conversion behind `NumberText` refuses it, as does every caller that converts after checking, so only the wording of the refusal differs;
- `ValidJSONNumber` is deliberately narrower than Python's `float()` (it refuses `.5`, `+1`, underscores), because a token no manifest can hold must not quietly become a number in a port.

## The measurements these answers rest on

The tests replay records rather than a paraphrase of them. Everything below was produced on the
interpreter the application this was cut out of runs on - CPython 3.11.9 on Windows, reached from Linux
as `ssh javrename "wsl -e <venv>/Scripts/python.exe C:/..."` - with the WSL system interpreter (3.12.3)
run alongside as a comparison.

| record | what it holds | its generator |
| --- | --- | --- |
| `evidence/gb_probe_pyjson_numbers.txt` | one line per numeric token: what `json.loads` decoded, what `json.dumps` wrote for that value, what `repr()` shows it as, and below that the same tokens through `float()` / `int()`. `numbers_test.go` replays the first section against `NumberText` and `FloatRepr`. | `evidence/gb_probe_pyjson_numbers.py` |
| `evidence/gb_probe_unit15_surrogate.txt` | both spellings of a lone surrogate through `utf-8` / `utf-16` / `utf-32` with and without `surrogatepass`, and what `int()` does to such a character. The refusing reading is held to these rows; the record names the interpreter that produced it. | measured through a session probe, so the file itself is the record |
| `evidence/gb_probe_unit15_escapes.txt`, `gb_probe_unit15_tags.txt` | which escape spellings survive a document (`"\ud800\ud801\udc00"` reads back as two characters), and the fixed-length tag form the keeping reading uses instead of searching the text. | `gb_probe_unit15_escapes.py`, `gb_probe_unit15_tags.py` |
| `evidence/gb_probe_unit17b.txt` | ordered containers, lone surrogates at every depth, out-of-range numbers, JSON whitespace - the answers `Repr` and `Str` are checked against, including the raw interpreter output. | `gb-probe-u17b.py` |
| `evidence/gb_probe_unit17c_printable.txt` | which characters may appear literally inside a `repr()`, as octets, with the wide ranges (`greek_Rho`, the astral format characters) that read the other way if they are reasoned out instead of read. | `gb-probe-u17c.py` |
| `evidence/webentry-unit15-review-r3.txt` | the review round that recorded why an escaped marker cannot be found by searching the raw text, and what the tag spelling costs a document. | a review transcript, kept because a claim in the code points at it |

Re-measuring is the point: `python gb_probe_pyjson_numbers.py > record.txt` reproduces the number rows on
whatever interpreter is being compared, and the test reads what came back.

## Where these answers are reached from

The application is [github_backup-go](https://github.com/hglasswater-boop/github_backup-go). Its JSONL
manifest reader asks for one value per line and words the refusal with the line number
(`internal/catalog`), its canonical writer re-spells decoded numbers (`internal/manifest`), an Engine.IO
packet and ffprobe's JSON output ask for one value (`internal/engineio`, `internal/preview`), two journal
names are spelled through `str()` on their way to a client (`internal/webtask`), and a request payload is
read with the keeping entry (`internal/websettings`, `internal/settings`). Comments in these files name
those callers as `internal/<name>`.

Tests that reach the record world - a manifest line losing its record type, an unknown type named with
`repr`, a blank line never reaching a decoder - stay upstream with the record world. What is tested here
is what a caller gets from this package alone.

## Checked by

`go test ./...` on either platform (nothing here asks the operating system anything), plus `-race` where
a C toolchain exists: the package holds no mutable state between calls, and that is the invariant the
detector is run against, since a manifest scan, a request body read and a settings writer reach these
functions from different goroutines at once.
