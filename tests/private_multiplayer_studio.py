"""Run two native Studio clients against a disposable Arclet Network fixture."""

import contextvars
import json
import os
import re
import subprocess
import ssl
import sys
import tempfile
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path
from types import SimpleNamespace
from urllib.error import HTTPError
from urllib.parse import urlparse
from urllib.request import Request, urlopen

sys.path.insert(0, os.environ["ARCLET_INSTANCE_STUDIO_DIR"])
from arclet_studio import match

base, first, second, *cert = json.load(sys.stdin)
target = urlparse(base)
assert target.hostname == "127.0.0.1" and target.port
if cert:
    assert target.scheme == "https"
    tls = ssl.create_default_context(cafile=cert[0])

    def private_api(origin, op, data):
        assert origin == base and op == "lobby"
        body = dict(data)
        bearer = body.pop("token")
        request = Request(origin + "/api/v1/services/private-multiplayer",
                          data=json.dumps(body).encode("utf-8"),
                          headers={"Authorization": "Bearer " + bearer,
                                   "Content-Type": "application/json"})
        try:
            with urlopen(request, context=tls, timeout=5) as response:
                return json.load(response)
        except HTTPError as error:
            print(f"Scoped {body['action']}: HTTP {error.code}", flush=True)
            raise

    match.api = private_api
else:
    assert target.scheme == "http"
match.SIM = os.environ["ARCLET_PRIVATE_CANARY_SIM"]
meta = {"id": "multiplayer-canary", "version": "0.1.0", "server": "pilot"}
log_stream = contextvars.ContextVar("studio_canary_log")


def capture_child(*args, **kwargs):
    if str(args[0][0]) == match.SIM:
        kwargs.update(stdout=log_stream.get(), stderr=subprocess.STDOUT)
    return subprocess.Popen(*args, **kwargs)


# Limit interception to the Studio helper, not subprocess globally.
match.subprocess = SimpleNamespace(Popen=capture_child)


def start(root, index, account):
    events = root / f"events-{index}"
    score = 100 + 8 * index
    events.write_text(
        f"10 A\n12 -\n{score} A\n{score + 2} -\n"
        "190 B\n192 -\n230 B\n232 -\n290 A\n292 -\n",
        encoding="utf-8",
    )
    log = root / f"studio-{index}.log"
    with log.open("w", encoding="utf-8") as output:
        key = log_stream.set(output)
        try:
            rc = match.sessions(base, account, meta, [
                "--realtime", "--frames", "430", "--input", str(events),
            ])
        finally:
            log_stream.reset(key)
    contents = log.read_text(encoding="utf-8")
    print(f"CANARY CLIENT {index}:\n{contents}", flush=True)
    assert rc == 0, (index, rc)
    return contents


with tempfile.TemporaryDirectory() as d, ThreadPoolExecutor(max_workers=2) as pool:
    root = Path(d)
    tasks = [pool.submit(start, root, i, user) for i, user in enumerate((first, second))]
    logs = [task.result() for task in tasks]

rooms = [re.findall(r"PILOT_MATCH_ASSIGNED (\S+)", output) for output in logs]
assert len(rooms[0]) == 1 and rooms[0] == rooms[1], rooms
for output in logs:
    assert "PILOT_MATCH_COMPLETE" in output
    assert re.findall(r"PILOT_INSTANCE_ZONE (\d+)", output) == ["1", "2"]
