# Phon web app

SolidJS 1.9 + TypeScript + Vite. Built into `web/dist`, embedded in the Go binary.

## Run

```sh
# server (repo root): a seeded local database and a session cookie
mkdir -p local && openssl rand -base64 32 > local/dev.key   # once
export PHON_MASTER_KEY=$(cat local/dev.key) PHON_DATA=local/dev-data \
       PHON_ORIGIN=http://localhost:5178 PHON_ADDR=127.0.0.1:8180
./bin/phon dev-seed your-subscriptions.opml > local/dev.cookie   # once
./bin/phon
# app (web/): http://localhost:5178, proxies /api to the server
npx vite --port 5178 --strictPort
# checks
npm run check          # tsc
npm run build          # tsc + production build
node tools/shot.mjs /queue /tmp/x.png   # signed-in screenshot (see the file header)
```

## Conventions

- **Port the artboard literally.** Each `*.dc.html` is HTML with inline styles and a
  small logic class. Copy the markup into JSX keeping the inline `style="…"` strings,
  the SVG paths, the copy and the aria labels. `{{x}}` placeholders, `<sc-if>` and
  `<sc-for>` become Solid expressions, `<Show>` and `<For>`. The artboard's sample
  data and prototype-only controls (theme switchers, "Start over") are not shipped.
- **Write px, exactly as the artboards do.** A build step (`pxrem.ts`) turns every px
  length in `.tsx` and `.css` into rem, so the interface-size setting scales the whole
  UI. SVG sizes must go through `style` (use `px(n)` from `ui/icons.tsx`, or a
  `style="width: 24px; height: 24px"` string), not `width`/`height` attributes.
- **Theme** comes from CSS variables on `<html>` (`theme.ts`): `--bg --card --ink --sub
  --icon --soft --soft2 --line --track --faint --glass --rim --sel --on-sel --sel-soft
  --accent --accent-text --tint`. Where an artboard writes `{{accent}}` use
  `var(--accent)`; `{{accentText}}` is `var(--accent-text)`; `{{tint}}` is `var(--tint)`.
  Never hardcode a theme colour. The player is the exception: it is tinted from the
  episode's artwork palette (`episode.palette`: background, ink, accent, dark), not the theme.
- **Fonts:** `class="serif"` (Fraunces 600) for screen titles and player episode titles;
  the system font everywhere else. Do not load anything from another origin.
- **No explanatory text** in the UI beyond what the artboard shows. Hidden scrollbars
  (`class="hs"` on scroll containers).
- **Layout:** a screen is `<div class="screen">…</div>` inside the page shell (see
  `screens/Inbox.tsx`); the dock and toast are rendered by `App.tsx`. Safe areas:
  `var(--safe-top)`, `var(--safe-bottom)`.
- **Data:** `api.ts` (typed `get/post/put/patch/del`, types for the JSON), `state.ts`
  (signals: `me`, `inbox`, `queue`, `library`; `refresh()`, `setState()`, `triage`,
  `showToast()`, `updateMe()`), `player.ts` (the one audio engine: `load(ep)`,
  `toggle()`, `seekTo()`, `position()`, `chapters()`, `rate()`, …; positions are in
  source seconds), `router.ts` (`navigate`, `back`, `link(to)`, `match`, `route`,
  `query`), `format.ts`. Read them before writing a screen.
- **Routes:** `/` Inbox, `/queue`, `/library`, `/library/:id` (a show), `/search`,
  `/settings` (+ sub-paths), `/episode/:id`, `/player` (+ sub-paths), `/admin`.
- **Shared files** (`api.ts`, `state.ts`, `player.ts`, `router.ts`, `format.ts`,
  `theme.ts`, `app.css`, `ui/*`, `App.tsx`): add to them when something is truly
  shared, never reformat or rewrite them; several people edit them at once.
- **Server API:** `internal/api/api.go` and `admin.go` list every route; the JSON
  shapes are the structs in `internal/store`. Auth routes are in `internal/auth/http.go`.
- **Touch:** hit targets at least 44 px; `button` for actions, `a {...link(to)}` for
  navigation; visible focus is already styled globally.
