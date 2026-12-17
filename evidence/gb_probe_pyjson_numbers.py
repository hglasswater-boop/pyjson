# Measures what a numeric token is worth in the two spellings this port keeps apart: json.dumps over
# the decoded value (which is what internal/manifest writes and what pyjson.NumberText must reproduce),
# and repr() (what reaches a Python message). Run it on the interpreter the application runs on; each
# row is one case, tab separated so nothing here has to be parsed out of prose.
#
#   ssh javrename "wsl -e /mnt/c/.../python.exe C:/Users/hglas/gb_probe_pyjson_numbers.py"
#
import json
import sys

print("python %s (%s)" % (sys.version.split()[0], sys.executable))
print("int_max_str_digits=%d" % sys.get_int_max_str_digits())
print("--- json.dumps over a decoded token, and repr of the same value ---")

LITERALS = [
    "0",
    "-0",
    "-0.0",
    "0.0",
    "1E+00",
    "1e2",
    "3.0",
    "3",
    "3.5",
    "-3.5",
    "0.1",
    "1.5e-3",
    "-1.5E-3",
    "1e-5",
    "0.00001",
    "0.000001",
    "1e16",
    "1E16",
    "10000000000000000.0",
    "9007199254740993",
    "-9007199254740993",
    "18446744073709551616",
    "-" + "9" * 30,
    "1e400",
    "-1e400",
    "1e-400",
    "-1e-400",
    "NaN",
    "-NaN",
    "Infinity",
    "-Infinity",
    "1e+15",
    "2.5E+2",
    "1e-320",
    "0e0",
    "-0e0",
    "0.00000000000000000000000000000000000000000000000000000000000000000000000000000000001",
    "1.7976931348623157e308",
    "1.7976931348623159e308",
    "5e-324",
    "4e-324",
    # refused by the grammar in both languages: each is a case the port must not accept quietly.
    ".5",
    "1.",
    "+1",
    "01",
    "1e",
    "1e+-2",
    "--1",
    "1..2",
    "",
    " 1",
    "1 ",
    "-" + "9" * 4301,
]

for literal in LITERALS:
    try:
        value = json.loads(literal)
    except Exception as exc:  # noqa: BLE001 - the record is the point
        print("in=%s\tloads=ERROR:%s:%s" % (literal, type(exc).__name__, exc))
        continue
    try:
        dumped = json.dumps(value)
    except Exception as exc:  # noqa: BLE001
        print(
            "in=%s\tloads=%r\tdumps=ERROR:%s:%s"
            % (literal, value, type(exc).__name__, exc)
        )
        continue
    print("in=%s\tloads=%r\tdumps=%s\trepr=%r" % (literal, value, dumped, repr(value)))

print("--- the same tokens through float() and int(), which is what the readers do next ---")
for literal in LITERALS:
    try:
        as_float = float(literal)
        float_text = repr(as_float)
    except Exception as exc:  # noqa: BLE001
        float_text = "ERROR:%s" % type(exc).__name__
    try:
        as_int = int(float(literal))
        int_text = str(as_int)
    except Exception as exc:  # noqa: BLE001
        int_text = "ERROR:%s" % type(exc).__name__
    print("in=%s\tfloat=%s\tint=%s" % (literal, float_text, int_text))
