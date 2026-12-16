# Arclet Store and Arclet ID

React + TypeScript. Run npm ci and npm run build to type-check and bundle the
Store at `/store/`, the console dashboard at `/id/`, and prepare the public landing at `/`. Compose performs these steps and serves the assets under /id/ on the
same origin as the API. Browser sessions use Secure, HttpOnly, SameSite=Strict
cookies. Use HTTPS on the public host.

The home view is semantic, static HTML for both locales. Edit the markup, copy
and styles in `home/`; the build assembles local media and creates the localized
documents. The small homepage script remembers the shared language preference
and forwards valid old game links without signing in or loading React.
