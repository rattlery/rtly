import json
import os
import pathlib
import queue
import signal
import subprocess
import sys
import tempfile
import threading
import time

rtly, twin = sys.argv[1], pathlib.Path(sys.argv[2])
failed = []


def check(name, good, detail=""):
    print("PASS" if good else "FAIL", name, str(detail)[:900], flush=True)
    if not good:
        failed.append(name)


class Editor:
    def __init__(self, root, trusted=True):
        self.server = subprocess.Popen([rtly, "lsp"], cwd=root, stdin=subprocess.PIPE, stdout=subprocess.PIPE)
        self.got = queue.Queue()
        self.seen = []
        self.number = 0
        threading.Thread(target=self.reads, daemon=True).start()
        self.result(self.ask("initialize", {
            "processId": None, "rootUri": root.as_uri(),
            "workspaceFolders": [{"uri": root.as_uri(), "name": root.name}],
            "capabilities": {"general": {"positionEncodings": ["utf-8"]}},
            "initializationOptions": {"trusted": trusted}}))
        self.tell("initialized", {})

    def reads(self):
        while True:
            length = 0
            while True:
                line = self.server.stdout.readline()
                if not line:
                    return
                if line == b"\r\n":
                    break
                key, _, value = line.decode().partition(":")
                if key.lower() == "content-length":
                    length = int(value)
            self.got.put(json.loads(self.server.stdout.read(length)))

    def send(self, message):
        body = json.dumps({"jsonrpc": "2.0"} | message).encode()
        self.server.stdin.write(b"Content-Length: %d\r\n\r\n" % len(body) + body)
        self.server.stdin.flush()

    def tell(self, method, params):
        self.send({"method": method, "params": params})

    def ask(self, method, params):
        self.number += 1
        self.send({"id": self.number, "method": method, "params": params})
        return self.number

    def next(self, until):
        message = self.got.get(timeout=max(0.1, until - time.time()))
        if "method" in message and "id" in message:
            self.send({"id": message["id"], "result": None})
        self.seen.append(message)
        return message

    def result(self, number, wait=120):
        until = time.time() + wait
        while True:
            message = self.next(until)
            if message.get("id") == number and "method" not in message:
                return message.get("result", message.get("error"))

    def published(self, uri, source, wait=60):
        until = time.time() + wait
        start = 0
        while True:
            for message in self.seen[start:]:
                if message.get("method") == "textDocument/publishDiagnostics" and message["params"]["uri"] == uri:
                    found = [d for d in message["params"]["diagnostics"] if d.get("source") == source]
                    if found:
                        return found
            start = len(self.seen)
            try:
                self.next(until)
            except queue.Empty:
                return []

    def open(self, path, text):
        uri = path.as_uri()
        self.tell("textDocument/didOpen", {"textDocument":
                  {"uri": uri, "languageId": "antt", "version": 1, "text": text}})
        return uri

    def at(self, method, uri, line, character):
        return self.result(self.ask(method, {"textDocument": {"uri": uri},
                           "position": {"line": line, "character": character}}))

    def format(self, uri):
        return self.result(self.ask("textDocument/formatting",
                           {"textDocument": {"uri": uri}, "options": {"tabSize": 2, "insertSpaces": True}}))

    def end(self):
        self.result(self.ask("shutdown", None))
        self.tell("exit", None)
        self.server.stdin.close()
        self.server.wait(timeout=60)


def apply(text, edits):
    lines = text.encode().split(b"\n")

    def offset(place):
        return sum(len(l) + 1 for l in lines[:place["line"]]) + place["character"]

    data = text.encode()
    for edit in sorted(edits, key=lambda e: offset(e["range"]["start"]), reverse=True):
        data = data[:offset(edit["range"]["start"])] + edit["newText"].encode() + data[offset(edit["range"]["end"]):]
    return data.decode()


def twice(editor, uri, text):
    first = editor.format(uri)
    if first is None:
        return None, None
    once = apply(text, first)
    editor.tell("textDocument/didChange", {"textDocument": {"uri": uri, "version": 2},
                "contentChanges": [{"text": once}]})
    second = editor.format(uri)
    return once, None if second is None else apply(once, second)


work = pathlib.Path(tempfile.mkdtemp())
(work / "antt-project.json").write_text('{"name": "scratch", "src": ".", "native-extensions": ["nat"]}\n')
source = """from Prim.Native.Nat use ℕ, suc, zero

abbrev pub double : ℕ → ℕ
double zero = zero
double (suc n) = suc (suc (double n))

four : ℕ
four    =    double 2

hole : ℕ → ℕ
hole n = ?h

wrong : ℕ
wrong = Type 0
"""
lib = work / "Lib.antt"
lib.write_text(source)
editor = Editor(work)
uri = editor.open(lib, source)
found = editor.published(uri, "antt")
check("an error from antt", any(d.get("severity") == 1 for d in found), json.dumps(found, ensure_ascii=False))
hover = json.dumps(editor.at("textDocument/hover", uri, 7, 13), ensure_ascii=False)
check("hover from antt", "ℕ" in hover, hover)
hover = json.dumps(editor.at("textDocument/hover", uri, 10, 10), ensure_ascii=False)
check("hover at a hole", "⊢" in hover and "n : ℕ" in hover, hover)
hover = json.dumps(editor.at("textDocument/hover", uri, 10, 1), ensure_ascii=False)
check("hover in a clause has its goals", "⊢" in hover, hover)
where = editor.at("textDocument/definition", uri, 7, 13)
check("definition from antt", where is not None, where)
for command, query, want in (("anttType", "double", "ℕ → ℕ"), ("anttNormalForm", "four", "4")):
    said = editor.result(editor.ask("workspace/executeCommand", {
        "command": "rattlery.server." + command, "arguments": [{"folder": uri, "query": query}]}))
    check(command, want in json.dumps(said, ensure_ascii=False), json.dumps(said, ensure_ascii=False))
once, again = twice(editor, uri, source)
check("format changes the text", once is not None and once != source, once)
check("format gives the same bytes twice", once is not None and once == again, again)

hover = json.dumps(editor.at("textDocument/hover", uri, 0, 0), ensure_ascii=False)
editor.format(uri)
plain = Editor(work, trusted=False)
plain.open(lib, once)
row = next(n for n, l in enumerate(once.split("\n")) if "double 2" in l)
col = len(once.split("\n")[row].split("double 2")[0].encode())
own_where = plain.at("textDocument/definition", uri, row, col)
own_hover = plain.at("textDocument/hover", uri, row, col)
print("our own answers:", own_where, own_hover, flush=True)
check("no antt in a folder that is not trusted",
      len(subprocess.run(["pgrep", "-f", "antt lsp"], capture_output=True, text=True).stdout.split()) == 1)
plain.end()

pids = subprocess.run(["pgrep", "-f", "antt lsp"], capture_output=True, text=True).stdout.split()
check("one antt runs", len(pids) == 1, pids)
for pid in pids:
    os.kill(int(pid), signal.SIGSTOP)
number = editor.ask("textDocument/definition", {"textDocument": {"uri": uri}, "position": {"line": row, "character": col}})
time.sleep(2)
early = any(m.get("id") == number and "method" not in m for m in list(editor.got.queue))
for pid in pids:
    os.kill(int(pid), signal.SIGKILL)
where = editor.result(number, 30)
check("antt killed mid request, our definition answers", not early and where == own_where and bool(where),
      [early, where, own_where])
hover = json.dumps(editor.at("textDocument/hover", uri, row, col), ensure_ascii=False)
check("our hover returns", hover == json.dumps(own_hover, ensure_ascii=False), [hover, own_hover])
editor.end()

(work / "Twin.antt").write_text((twin / "proofs" / "Lib.antt").read_text())
editor = Editor(work)
text = (work / "Twin.antt").read_text()
uri = editor.open(work / "Twin.antt", text)
found = editor.published(uri, "antt", 60)
print("twin proofs/Lib.antt in a project:", json.dumps(found, ensure_ascii=False)[:900], flush=True)
editor.end()

editor = Editor(twin)
for path in sorted(twin.glob("*/*.antt")):
    text = path.read_text()
    uri = editor.open(path, text)
    found = editor.published(uri, "antt", 60)
    name = path.parent.name + "/" + path.name
    print("twin", name, "antt diagnostics:", len(found), json.dumps(found, ensure_ascii=False)[:600], flush=True)
    line = next((n for n, l in enumerate(text.split("\n")) if " : " in l and l[:1].isalpha()), 0)
    print("twin", name, "hover:", json.dumps(editor.at("textDocument/hover", uri, line, 0), ensure_ascii=False)[:400])
    once, again = twice(editor, uri, text)
    print("twin", name, "format:", "none" if once is None else ("changed" if once != text else "kept"),
          "same twice:", once is not None and once == again, flush=True)
editor.end()
print("failed:", failed)
sys.exit(1 if failed else 0)
