"""Opt-in interval test of the Store publisher's real archive client and the Go route."""
import hashlib
import io
import json
import os
from pathlib import Path
import ssl
import sys
import tempfile
from urllib.parse import parse_qs, urlsplit
from urllib.request import HTTPSHandler, ProxyHandler, Request, build_opener

sys.path.insert(0, os.environ["ARCLET_TEST_STORE_TOOLS"])
from archived_source import ArchivedSource, NETWORK_ORIGIN, AUDIENCE, NoRedirect

size = os.environ["ARCLET_TEST_SOURCE_SIZE"]
tag = os.environ["ARCLET_TEST_SOURCE_DIGEST"]
review = dict(id=int(os.environ["ARCLET_TEST_SOURCE_REVIEW"]), game="test-game", sha512=tag)
workload = os.environ["ARCLET_TEST_SOURCE_FIXTURE_TOKEN"]
transport = build_opener(
    ProxyHandler({}), HTTPSHandler(context=ssl.create_default_context(cafile=os.environ["ARCLET_TEST_SOURCE_CA"])), NoRedirect(),
)


class FixtureIdentity(io.BytesIO):
    status = 200


def local_endpoints(request, *, timeout):
    loc = urlsplit(request.full_url)
    header = request.get_header("Authorization")
    if loc.hostname == "publisher.actions.githubusercontent.com":
        assert parse_qs(loc.query)["audience"] == [AUDIENCE] and header == "Bearer fixture-runner"
        return FixtureIdentity(json.dumps(dict(value=workload)).encode())
    assert loc.netloc == urlsplit(NETWORK_ORIGIN).netloc and header == "Bearer " + workload
    assert loc.path == f"/api/v1/internal/store-builds/{review['id']}/{review['game']}/{tag}" and not loc.query
    return transport.open(Request(
        os.environ["ARCLET_TEST_SOURCE_URL"] + loc.path, headers=request.headers, method="GET",
    ), timeout=timeout)


client = ArchivedSource(size, NETWORK_ORIGIN, dict(
    ACTIONS_ID_TOKEN_REQUEST_URL="https://publisher.actions.githubusercontent.com/fixture",
    ACTIONS_ID_TOKEN_REQUEST_TOKEN="fixture-runner",
))
client.open = local_endpoints
with tempfile.TemporaryDirectory() as work, client.stage(review, work) as path:
    path = Path(path)
    assert path.stat().st_size == int(size)
    with path.open("rb") as file:
        assert hashlib.file_digest(file, "sha512").hexdigest() == tag
print("ok real Store archive client retrieved exactly 128 MiB from the authenticated Go source route")
