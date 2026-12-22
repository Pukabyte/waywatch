# Appearance

Open **Settings > Appearance**. The choices are stored in the browser, so each
device keeps its own.

- **Mode**: dark, light, or match the system. When matching the system you pick
  one theme for dark and one for light.
- **Theme**: a whole look, with its own surfaces, accent and background glow.
  - Dark: Midnight (default), Cinema, Ember, Forest, Aurora, Graphite and True
    black. Graphite is closest to the look before themes. True black suits OLED
    screens.
  - Light: Daylight (default), Paper, Blossom and Sage.
- **Accent color**: keep the theme's own accent or replace it. Choosing another
  theme returns to that theme's accent.
- **Density** and **Reduce motion**.

## Adding a theme

Add a `[data-palette='<id>']` block to `frontend/src/lib/themes.css` and an entry
to `frontend/src/lib/themes.ts`. `themes.test.ts` checks that text in every theme,
with every accent, meets WCAG AA contrast.
