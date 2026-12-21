"""Offline v1 documents in the Arclet Store publisher's wire shape."""
from urllib.parse import urlsplit

base = 'https://ostapyrih.github.io/Arclet-Store/'


def proxy_path(url):
    path=urlsplit(url).path
    prefix='/api/v1/store/catalog/'
    return path.removeprefix(prefix) if path.startswith(prefix+'v1/') else None

proxy_headers={'X-Arclet-Store-Protocol':'1'}

def fulfill_v1(route, files, status=200):
    path = proxy_path(route.request.url)
    assert path in files, path
    return route.fulfill(status=status, json=files[path], headers=proxy_headers)


def verified_listing(port):
    """Select a currently installable game from the same verified server used for enqueue."""
    import json
    from urllib.request import urlopen
    base=f"http://127.0.0.1:{port}/api/v1/store/catalog/v1/"
    def read(path):
        with urlopen(base+path, timeout=15) as response:
            assert response.headers["X-Arclet-Store-Protocol"]=="1"
            return json.load(response)
    index=read("index.json"); rev=index["revision"]
    for i in range(1,index["pages"]+1):
        for row in read(f"{rev}/pages/{i}.json")["games"]:
            version=tuple(map(int,row["version"].split(".")))
            code=version[0]<<16|version[1]<<8|version[2]
            if code>1:
                return row["id"],row["version"],dict(catalog_revision=rev, version=code)
    raise RuntimeError("local proxy has no native games for the Compose smoke")

def use_v1_catalog(page, games=(), revision='1'*64):
    files = v1_documents(dict(games=games),revision)
    page.route('**/api/v1/store/catalog/v1/**', lambda route: fulfill_v1(route, files))


def v1_documents(catalog, revision='1'*64):
    """Public pages contain summary fields; full details only under the revision."""
    games = []
    for g in catalog['games']:
        g = dict(g)  # `size` is the fixtures' shorthand for both packages
        package = dict(url=base+'games/demo.arc', size=g.pop('size',1024), sha512='a'*128, build_sha512='b'*128)
        games.append({'targets':dict(esp32=package,esp32s3=package),**g})
    scope = dict(format=1, revision=revision)
    prefix = 'v1/'+revision
    pages = [games[i:i+8] for i in range(0, len(games), 8)]
    files = {'v1/index.json': dict(scope, date='2026-12-16', schema="arclet-store-v1", pages=len(pages), total=len(games))}
    fields = ('id', 'name', 'genre', 'version', 'min_system', 'abi', 'display', 'requires',
              'icon_base64', 'cover', 'kind', 'publisher', 'author', 'server')
    for n, rows in enumerate(pages, 1):
        summaries = [dict({k:g[k] for k in fields if k in g},
                          targets={name:dict(size=p['size']) for name,p in g['targets'].items()},
                          description={lang: str(body)[:30] for lang, body in g.get('description', {}).items()})
                     for g in rows]
        files[f'{prefix}/pages/{n}.json'] = dict(scope, page=n, games=summaries)
    for game in games:
        files[f"{prefix}/games/{game['id']}.json"] = dict(scope, game=game)
    return files
