"""A native two-client Runtime smoke. Run via disposable Go fixture only."""
import threading
import json
import os
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path
import sys
import tempfile

sys.path.insert(0, os.environ["ARCLET_INSTANCE_STUDIO_DIR"])
from arclet_studio import match

base, first, second = json.load(sys.stdin)
assert base.startswith("http://127.0.0.1:")
match.SIM = os.environ["ARCLET_INSTANCE_STUDIO_PILOT"]
meta = {"id":"garden","version":"0.1.0"}
real_api=match.api
faulted=threading.Event()
def isolated_fault(current_base,op,data):
    response=real_api(current_base,op,data)
    if data.get("action")=="instanceTransfer" and data.get("token")==first["token"] and not faulted.is_set():
        # A non-existent admission on the local server exercises a missing UDP
        # ACK without contacting an outside host or disturbing the old socket.
        response={**response,"ticket":"0"*64}
        faulted.set()
    return response
match.api=isolated_fault

def start(which, account):
    with tempfile.TemporaryDirectory() as d:
        path=Path(d)/"events"
        path.write_text("120 A\n122 -\n" if which else "")
        result=match.sessions(base,account,meta,["--realtime","--frames","320","--input",str(path)])
        assert result==0,(which,result)

with ThreadPoolExecutor(max_workers=2) as pool:
    for ticket in (pool.submit(start, True, first),pool.submit(start, False, second)):
        ticket.result()
