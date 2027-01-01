import json
import pathlib
import subprocess
import sys
import threading
import time

antt, root, name = sys.argv[1:4]
path = pathlib.Path(root, name)
uri = path.as_uri()
child = subprocess.Popen([antt, "lsp"], cwd=root, stdin=subprocess.PIPE, stdout=subprocess.PIPE)


def read():
    while True:
        length = 0
        while True:
            line = child.stdout.readline()
            if not line:
                return
            if line.lower().startswith(b"content-length:"):
                length = int(line.split(b":")[1])
            if line == b"\r\n":
                break
        print("<-", child.stdout.read(length).decode()[:1500], flush=True)


def send(method, params, ident=None):
    body = {"jsonrpc": "2.0", "method": method, "params": params}
    if ident is not None:
        body["id"] = ident
    raw = json.dumps(body).encode()
    print("->", method, flush=True)
    child.stdin.write(b"Content-Length: %d\r\n\r\n" % len(raw) + raw)
    child.stdin.flush()
    time.sleep(3)


threading.Thread(target=read, daemon=True).start()
doc = {"uri": uri}
at = {"textDocument": doc, "position": {"line": 2, "character": 5}}
send("initialize", {"processId": None, "rootUri": pathlib.Path(root).as_uri(), "capabilities": {}}, 1)
send("initialized", {})
send("textDocument/didOpen", {"textDocument": {"uri": uri, "languageId": "antt", "version": 1, "text": path.read_text()}})
time.sleep(20)
send("textDocument/hover", at, 2)
send("textDocument/definition", at, 3)
send("textDocument/formatting", {"textDocument": doc, "options": {"tabSize": 2, "insertSpaces": True}}, 4)
send("textDocument/semanticTokens/full", {"textDocument": doc}, 5)
send("shutdown", None, 6)
send("exit", None)
child.wait(timeout=30)
print("exit", child.returncode)
