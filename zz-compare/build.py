import json
import pathlib
import subprocess
import sys

ws = pathlib.Path(sys.argv[1]).resolve()
out = pathlib.Path(sys.argv[2]).resolve()
cases = json.loads((pathlib.Path(__file__).resolve().parent / "cases.json").read_text(encoding="utf-8"))


def put(path, text):
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(text, encoding="utf-8")


put(ws / "MODULE.bazel",
    'module(name = "ws", version = "0.1.0")\nbazel_dep(name = "rattle")\n'
    'local_path_override(module_name = "rattle", path = "../rattle-src/rattle")\n')
put(ws / ".bazelversion", "9.3.1\n")
results = {}
for name, (src, call) in cases.items():
    main = '#[unconfined]\nfn main() {\n    println!("{:?}", ' + call + ");\n}\n"
    put(ws / name / "src/main.rt", "#![dialect(Rust)]\n" + src + main)
    put(ws / name / "BUILD.bazel",
        'load("@rattle//bazel:rules.bzl", "rattle_binary")\n'
        f'rattle_binary(name = "{name}", deps = ["@rattle//library/std"])\n')
for name in cases:
    built = subprocess.run(["bazel", "build", f"//{name}"], cwd=ws, capture_output=True, text=True, check=False)
    if built.returncode != 0:
        results[name] = {"built": False, "why": built.stderr[-2500:]}
        continue
    ran = subprocess.run([ws / "bazel-bin" / name / name], capture_output=True, text=True, timeout=60, check=False)
    results[name] = {"built": True, "exit": ran.returncode, "stdout": ran.stdout}
put(out / "result.json", json.dumps(results, indent=1))
for name, got in results.items():
    print(name, got.get("stdout", "not built"))
