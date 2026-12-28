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

## Quality badges

**Settings > Appearance > Quality badges** (needs `settings.manage`) takes the
address of a badge pack and shows its badges on Live Activity, in play details
and in the library's item list, for everyone. Without a pack there are none.

Packs use the [Nuvio JSON format](https://nuviobadges.com/json-format.html): a
regular expression for each badge, with an image or a coloured text tag. Use
the address of the JSON file; the page of a file on GitHub works too. It must be
an `https://` address on the public internet. **Reload** picks up changes the
author made; Waywatch does not check for them itself.

Which badges can appear depends on what the media server reports:

| | Resolution, codecs | HDR format | Remux, WEB-DL, Atmos, IMAX, streaming service |
| --- | --- | --- | --- |
| Plex, Emby, Jellyfin, live | Yes | Yes | Yes, when the file name says so |
| Silo, live | Yes | Only that a tone-mapped source is HDR | No, Silo does not report file names |
| Play details | Yes, no audio | No | No |
| Library items | Yes | Yes | No |

Badges describe the file, not what is delivered when it is transcoded.

From a file name Waywatch uses only the part that describes the release, such as
`2160p.WEB-DL.DDP5.1.Atmos.H.265-GROUP`. Accounts that can see a stream can
see that part. The folder and the title are never used and nothing is stored.

## Adding a theme

Add a `[data-palette='<id>']` block to `frontend/src/lib/themes.css` and an entry
to `frontend/src/lib/themes.ts`. `themes.test.ts` checks that text in every theme,
with every accent, meets WCAG AA contrast.
