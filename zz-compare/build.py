import json
import pathlib
import subprocess
import sys

here = pathlib.Path(__file__).resolve().parent
cases = json.loads((here.parent / "internal/gaps/testdata/compiled.json").read_text(encoding="utf-8"))
claims = json.loads((here / "claims.json").read_text(encoding="utf-8"))
ws = pathlib.Path(sys.argv[1]).resolve()
out = pathlib.Path(sys.argv[2]).resolve()
DEPS = 'deps = ["@rattle//library/std"]'
HEAD = "#![dialect(Rust)]\n"


def put(path, text):
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(text, encoding="utf-8")


def argument(text):
    return "&" + text if text.startswith("[") else text


def program(name, case, calls):
    lines = "".join(
        f'    println!("{at} {{:?}}", f({", ".join(map(argument, call["in"]))}));\n'
        for at, call in calls
    )
    put(ws / name / "src/main.rt", HEAD + case["src"] + "#[unconfined]\nfn main() {\n" + lines + "}\n")
    put(ws / name / "BUILD.bazel",
        f'load("@rattle//bazel:rules.bzl", "rattle_binary")\nrattle_binary(name = "{name}", {DEPS})\n')


put(ws / "MODULE.bazel",
    'module(name = "ws", version = "0.1.0")\nbazel_dep(name = "rattle")\n'
    'local_path_override(module_name = "rattle", path = "../rattle-src/rattle")\n')
put(ws / ".bazelversion", "9.3.1\n")
AUTO = "pub from Rattle.core.specs.Lemmas.Auto use auto as default_tactic\n"

wanted = {}
for case in []:
    returning = [(at, c) for at, c in enumerate(case["calls"]) if c["out"] != "panic"]
    panicking = [(at, c) for at, c in enumerate(case["calls"]) if c["out"] == "panic"]
    if returning:
        program(case["name"], case, returning)
        wanted[case["name"]] = (case, returning)
    if panicking:
        name = "p" + case["name"][1:]
        program(name, case, panicking[:1])
        wanted[name] = (case, panicking[:1])

for at, claim in enumerate(claims):
    name = f"k{at:02}"
    put(ws / name / "src/lib.rt", HEAD + claim["src"])
    put(ws / name / "proofs/Lib.antt", AUTO)
    put(ws / name / "BUILD.bazel",
        f'load("@rattle//bazel:rules.bzl", "rattle_library")\nrattle_library(name = "{name}", {DEPS})\n')


def bazel(*args):
    return subprocess.run(["bazel", *args], cwd=ws, capture_output=True, text=True, check=False)


def errors(text, name):
    lines = text.splitlines()
    found = [i for i, line in enumerate(lines) if f"{name}/src/" in line]
    return "\n".join(lines[max(found[0] - 6, 0): found[0] + 6]) if found else ""


built = bazel("version")
put(out / "build.log", built.stdout + built.stderr)
results = {}
for name in wanted:
    binary = ws / "bazel-bin" / name / name
    if not binary.exists():
        results[name] = {"built": False, "why": errors(built.stderr, name)}
        continue
    ran = subprocess.run([binary], capture_output=True, text=True, timeout=60, check=False)
    results[name] = {"built": True, "exit": ran.returncode, "stdout": ran.stdout, "stderr": ran.stderr[-400:]}

proofs = []
for at, claim in enumerate(claims):
    got = bazel("build", f"//k{at:02}")
    proofs.append({"holds": claim["holds"], "proved": got.returncode == 0, "why": got.stderr[-1500:], "src": claim["src"]})
put(out / "result.json", json.dumps({"programs": results, "claims": proofs}, indent=1))

import re
found = []
for path in (ws.parent / "rattle-src").rglob("*.rt"):
    lines = path.read_text(encoding="utf-8", errors="replace").splitlines()
    uses = [line for line in lines if line.startswith("use ")]
    for line in lines:
        if re.search(r"(requires|ensures|invariant).*(get_elem\?|length \w+\.now|≠)", line):
            found.append({"file": path.name, "line": line.strip(), "uses": uses})
            break
put(out / "hints.json", json.dumps(found[:60], indent=1))
unbuilt = [n for n, r in results.items() if not r["built"]]
different = []
for name, (case, calls) in wanted.items():
    r = results[name]
    if not r["built"]:
        continue
    if name.startswith("p"):
        if r["exit"] == 0:
            different.append((name, case["src"], calls[0][1]["in"], "ran", r["stdout"]))
        continue
    printed = dict(line.split(" ", 1) for line in r["stdout"].splitlines())
    for at, call in calls:
        if printed.get(str(at)) != call["out"]:
            different.append((name, case["src"], call["in"], call["out"], printed.get(str(at), r["stderr"])))
            break
print("programs", len(results), "unbuilt", len(unbuilt), "different", len(different))
print("claims", len(proofs), "as expected", sum(p["holds"] == p["proved"] for p in proofs))
for item in different[:30]:
    print(item)
for name in unbuilt[:8]:
    print(name, wanted[name][0]["src"], results[name]["why"])
