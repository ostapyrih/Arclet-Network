"""Offline v1 documents in the Arclet Store publisher's wire shape."""
base = 'https://ostapyrih.github.io/Arclet-Store/'


def fulfill_v1(route, files, status=200):
    path = route.request.url.removeprefix(base)
    assert path in files, path
    return route.fulfill(status=status, json=files[path], headers={'access-control-allow-origin': '*'})


def use_v1_catalog(page, games=()):
    files = v1_documents(dict(games=games))
    page.route(base+'v1/**', lambda route: fulfill_v1(route, files))


def v1_documents(catalog, revision='1'*64):
    """Public pages contain summary fields; full details only under the revision."""
    games = catalog['games']
    scope = dict(format=1, revision=revision)
    prefix = 'v1/'+revision
    pages = [games[i:i+8] for i in range(0, len(games), 8)]
    files = {'v1/index.json': dict(scope, date='2026-12-16', pages=len(pages), total=len(games))}
    fields = ('id', 'name', 'genre', 'version', 'size', 'arch', 'min_system', 'abi', 'display', 'requires',
              'icon_base64', 'cover', 'kind', 'publisher', 'author', 'server')
    for n, rows in enumerate(pages, 1):
        summaries = [dict({k:g[k] for k in fields if k in g},
                          description={lang: str(body)[:30] for lang, body in g.get('description', {}).items()})
                     for g in rows]
        files[f'{prefix}/pages/{n}.json'] = dict(scope, page=n, games=summaries)
    for game in games:
        files[f"{prefix}/games/{game['id']}.json"] = dict(scope, game=game)
    return files
