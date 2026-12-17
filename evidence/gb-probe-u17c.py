"""What pathlib really does when a name cannot be read or opened, on the app's own interpreter.

Round 2 of the task-control review asks which failures of a journal folder mean "there are no
journals" (:827-829 of web.py) and which ones reach the framework's server-error page. That split is
made by CPython's pathlib, not by the OS alone, so this prints the interpreter's own source for the
two paths in question and measures a real Access Denied through the NTFS ACL (os.chmod changes
nothing here, as round one's run showed).
"""

import inspect
import json
import os
import pathlib
import subprocess
import sys
import tempfile

print("interpreter", sys.version.split()[0], sys.platform)

# The split between "no such name" and "a real error" inside pathlib.
try:
    module_source = inspect.getsource(pathlib)
except (OSError, TypeError) as exc:
    print("pathlib source unavailable:", type(exc).__name__, ascii(getattr(pathlib, "__file__", None)))
    module_source = ""
for line in module_source.splitlines():
    if "_IGNORED" in line or "_IGNORE_WIN" in line or "WINERR" in line.upper():
        print("const:", ascii(line.strip()))

for target in ("_ignore_error",):
    helper = getattr(pathlib, target, None)
    if helper is None:
        print(target, "not a module-level name")
        continue
    print("--- source of", target, "---")
    try:
        print(inspect.getsource(helper))
    except (OSError, TypeError) as exc:
        print("unavailable:", type(exc).__name__)

print("--- source of Path.exists ---")
try:
    print(inspect.getsource(pathlib.Path.exists))
except (OSError, TypeError) as exc:
    print("unavailable:", type(exc).__name__)

# What the wildcard walk does when listing a folder fails.
for name, obj in (("Path.glob", pathlib.Path.glob), ("Path._glob", getattr(pathlib.Path, "_glob", None)),
                  ("Path._iterdirs", getattr(pathlib.Path, "_iterdirs", None)),
                  ("_WildcardSelector._select", getattr(
                      getattr(pathlib, "_WildcardSelector", None), "_select", None)),
                  ("_make_selector", getattr(pathlib.Path, "_make_selector", None))):
    if obj is None:
        print(name, "absent in this version")
        continue
    try:
        source = inspect.getsource(obj)
    except (OSError, TypeError) as exc:
        print(name, "has no readable source:", type(exc).__name__)
        continue
    hits = [line.rstrip() for line in source.splitlines()
            if "scandir" in line or "except OSError" in line or "ignore" in line]
    print("---", name, "lines that touch listing or errors ---")
    for line in hits:
        print(ascii(line))

root = pathlib.Path(tempfile.mkdtemp(prefix="gb-u17c-"))
target = root / "locked"
target.mkdir()
(target / "c.json").write_text('{"phase":"unlink_push_rollback_pending"}')
a_file = root / "plain.json"
a_file.write_text('{"phase":"x"}')


def icacls(path, *args):
    # Only the named object loses its inherited ACEs, so the folder above it stays traversable and a
    # failure below can only come from the object itself.
    result = subprocess.run(
        ["icacls", str(path)] + list(args), capture_output=True, text=True, check=False)
    return (result.returncode, result.stdout.strip().splitlines()[-1:], result.stderr.strip())


print("granting nothing to the folder:", icacls(target, "/inheritance:r")[0])
for label, call in (
    ("stat of the folder", lambda: target.stat()),
    ("exists of the folder", lambda: target.exists()),
    ("exists of a file inside it", lambda: (target / "c.json").exists()),
    ("glob inside it", lambda: [p.name for p in target.glob("*.json")]),
    ("open of the file inside it", lambda: open(target / "c.json", "r", encoding="utf-8").read()),
    ("is_file of the file", lambda: (target / "c.json").is_file()),
):
    try:
        value = call()
        print(label, "answered", ascii(value if not isinstance(value, os.stat_result) else "stat ok"))
    except Exception as exc:
        print(label, "raises", type(exc).__name__, "errno", getattr(exc, "errno", None),
              ascii(str(exc)[:80]))

# A single file whose bytes cannot be opened but can be stat'ed.
sub = root / "sub"
sub.mkdir()
no_read = sub / "nr.json"
no_read.write_text('{"phase":"x"}')
print("granting nothing to one file:", icacls(no_read, "/inheritance:r")[0])
for label, path in (("exists", no_read), ("is_file", no_read)):
    try:
        print(label, "of a file that cannot be read:", getattr(path, label)())
    except Exception as exc:
        print(label, "of a file that cannot be read raises", type(exc).__name__,
              "errno", getattr(exc, "errno", None))
try:
    with open(no_read, "r", encoding="utf-8") as stream:
        print("opened the unreadable file:", len(stream.read()))
except Exception as exc:
    print("open of an unreadable file raises", type(exc).__name__, "errno",
          getattr(exc, "errno", None), ascii(str(exc)[:80]))

# Would web.py's own guard catch that? The except at :833 is bare Exception, so ask what class it is.
try:
    with open(no_read, "r", encoding="utf-8") as stream:
        json.load(stream)
except Exception as exc:
    print("json.load of an unreadable file raises", type(exc).__name__,
          "a subclass of Exception:", isinstance(exc, Exception),
          "a subclass of RuntimeError:", isinstance(exc, RuntimeError))

try:
    json.load(open(a_file, "r", encoding="utf-8"))
    print("the readable file parsed")
except Exception as exc:
    print("readable file raises", type(exc).__name__)

# Whether a folder listed with no read permission still answers exists(): the errno decides.
print("_ignore_error of a PermissionError:", end=" ")
ignorer = getattr(pathlib, "_ignore_error", None)
if ignorer is not None:
    print(ignorer(PermissionError(13, "Permission denied")))
    print("_ignore_error of a FileNotFoundError:", ignorer(FileNotFoundError(2, "No such file")))
    print("_ignore_error of a NotADirectoryError:", ignorer(NotADirectoryError(20, "Not a directory")))
    print("_ignore_error of an IsADirectoryError:", ignorer(IsADirectoryError(21, "Is a directory")))
