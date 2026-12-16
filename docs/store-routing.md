# Public Store routes

The Store's canonical entry is `https://arclet.ostapyrih.com/store/` and
the canonical product share link is `/store/#game-id`. `/store` returns a
308 with its query intact; a browser retains the fragment. The homepage is independently indexable in English at `/` and in Ukrainian at
`/?lang=uk`. It links to the Store without requiring JavaScript. Locale is
compatible with the Store and ID app’s saved language.
Individual product fragments are client-side views of the Store, not
separate crawlable HTML documents.

The browser checks legacy `/#game-id` and `/?game=game-id` links against the
same published web catalog, then uses `location.replace` for known game IDs.
Unknown and invalid legacy targets stay on the homepage. Keep `boards`,
`content`,
`developers`, and `about` reserved for landing anchors, even if a game uses
that ID; new product links under `/store/#…` are unambiguous. Add future
landing anchor IDs in `web/site-route.ts`. After signing in through
`/id/?game=game-id`, the browser returns to that game's Store page.
The firmware catalog, downloads, signatures, and API routes are unchanged.

The sample [Caddy config](Caddyfile) proxies all paths, so it needs no route
rule changes. If a hosted proxy uses path allowlists, forward both `/store`
and `/store/` unchanged. After the approved homepage deployment, check the
HTTPS edge redirects `/store` to `/store/`, serves `/store/` as HTML,
and leaves both `/#boards` and `/#microcity` working in a browser.

Current cross-repo link inventory: Arclet-Store README's **Browse games**
should point to `/store/` when the route ships. CLI/OS/Studio values for the
Network origin, `/id/` links, SDK/Docs links to Developer Console, and the
GitHub Pages signed catalog in Arclet-Store should remain as-is. Future
Hackaday game links should use `/store/#game-id`; old game links are covered
by the client bridge.
