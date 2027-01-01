import json
import pathlib
import subprocess
import sys
import tempfile

twin = pathlib.Path(sys.argv[1])
work = pathlib.Path(tempfile.mkdtemp())
(work / "antt-project.json").write_text('{"name": "scratch", "src": ".", "native-extensions": ["nat"]}\n')
source = """mod scratch where
from Prim.Native.Nat use suc, zero

double : ℕ → ℕ
double zero = zero
double (suc n) = suc (suc (double n))

four : ℕ
four = double 2

hole : ℕ → ℕ
hole n = ?h

wrong : ℕ
wrong = Type 0
"""
source = source.replace("mod scratch where\n", "")
(work / "Lib.antt").write_text(source)


def run(*args, cwd=work):
    print("== $", " ".join(args), flush=True)
    done = subprocess.run(args, cwd=cwd, capture_output=True, text=True, timeout=300)
    print(done.stdout[:6000])
    print("-- stderr", done.stderr[:3000])
    print("-- exit", done.returncode, flush=True)


run("antt", "check", "--goals", "Lib.antt")
run("antt", "check", "--goals", ".")
for where in ["", ":3:1", ":8:8", ":8:15", ":11:10", ":11:6", ":5:20", ":14:9", ":8:8-8:16"]:
    run("antt", "info", "--json", "Lib.antt" + where)
run("antt", "type", "Lib.antt", "double")
run("antt", "type", "Lib.antt", "nothing")
run("antt", "nf", "Lib.antt", "four")
run("antt", "fmt", "--stdout", "Lib.antt")


def frame(message):
    body = json.dumps(message).encode()
    return b"Content-Length: %d\r\n\r\n" % len(body) + body


def session(label, root, name, text, asks, encodings):
    print("== lsp", label, flush=True)
    server = subprocess.Popen(["antt", "lsp"], cwd=root, stdin=subprocess.PIPE, stdout=subprocess.PIPE)
    uri = (root / name).as_uri()

    def send(message):
        print("->", json.dumps(message)[:300], flush=True)
        server.stdin.write(frame({"jsonrpc": "2.0"} | message))
        server.stdin.flush()

    def read():
        length = 0
        while True:
            line = server.stdout.readline()
            if not line:
                raise SystemExit("antt ended")
            if line == b"\r\n":
                break
            key, _, value = line.decode().partition(":")
            if key.lower() == "content-length":
                length = int(value)
        got = json.loads(server.stdout.read(length))
        print("<-", json.dumps(got, ensure_ascii=False)[:2500], flush=True)
        return got

    def until(ident):
        while read().get("id") != ident:
            pass

    send({"id": 1, "method": "initialize", "params": {"processId": None, "rootUri": root.as_uri(),
          "capabilities": {"general": {"positionEncodings": encodings}}}})
    until(1)
    send({"method": "initialized", "params": {}})
    send({"method": "textDocument/didOpen", "params": {"textDocument":
          {"uri": uri, "languageId": "antt", "version": 1, "text": text}}})
    for number, (method, params) in enumerate(asks, 2):
        send({"id": number, "method": method, "params": {"textDocument": {"uri": uri}} | params})
        until(number)
    changed = text.replace("four = double 2", "four = double 3")
    send({"method": "textDocument/didChange", "params": {"textDocument": {"uri": uri, "version": 2},
          "contentChanges": [{"text": changed}]}})
    send({"method": "textDocument/didSave", "params": {"textDocument": {"uri": uri}}})
    send({"id": 90, "method": "textDocument/hover", "params": {"textDocument": {"uri": uri},
          "position": {"line": 7, "character": 8}}})
    until(90)
    send({"method": "textDocument/didClose", "params": {"textDocument": {"uri": uri}}})
    send({"id": 99, "method": "shutdown"})
    until(99)
    send({"method": "exit"})
    server.stdin.close()
    server.wait(timeout=60)
    print("exit", server.returncode)


def at(line, character):
    return {"position": {"line": line, "character": character}}


asks = [
    ("textDocument/hover", at(7, 8)),
    ("textDocument/hover", at(10, 9)),
    ("textDocument/hover", at(0, 0)),
    ("textDocument/definition", at(7, 8)),
    ("textDocument/formatting", {"options": {"tabSize": 2, "insertSpaces": True}}),
    ("textDocument/semanticTokens/full", {}),
    ("textDocument/completion", at(7, 8)),
]
session("scratch utf8", work, "Lib.antt", source, asks, ["utf-8", "utf-16"])


def twice(path):
    first = subprocess.run(["antt", "fmt", "--stdout", str(path)], capture_output=True, timeout=300)
    copy = pathlib.Path(tempfile.mkdtemp()) / path.name
    copy.write_bytes(first.stdout)
    second = subprocess.run(["antt", "fmt", "--stdout", str(copy)], capture_output=True, timeout=300)
    print("fmt", path.name, first.returncode, second.returncode, "bytes", len(first.stdout),
          "same", first.stdout == second.stdout, "changed", first.stdout != path.read_bytes(),
          first.stderr[:300], second.stderr[:300])


for found in sorted(twin.glob("*/*.antt")):
    twice(found)

copy = pathlib.Path(tempfile.mkdtemp())
text = (twin / "specs" / "Lib.antt").read_text()
start = text.index("from RattleGenerated.Prelude use")
end = text.index("from native.List use")
text = text[:start] + text[end:]
(copy / "antt-project.json").write_text('{"name": "twinspecs", "src": ".", "native-extensions": ["nat"]}\n')
(copy / "Lib.antt").write_text(text)
run("antt", "check", "--goals", "Lib.antt", cwd=copy)
line = text.splitlines().index("hex_digit n = (leb 48 n && leb n 57) || (leb 97 n && leb n 102)")
session("twin specs copy", copy, "Lib.antt", text,
        [("textDocument/hover", at(line, 16)), ("textDocument/hover", at(line - 1, 12)),
         ("textDocument/definition", at(line, 16))], ["utf-16"])
