# Validation

- `pnpm check` (frontend): zero errors, zero warnings.
- `pnpm test` (frontend): 22 files, 234 tests passed.
- `pnpm build`: production SPA build passed.
- `DEMO_BASE='' pnpm build:demo`: sample-data demo build passed.
- `pnpm check` (e2e): TypeScript passed.
- Chromium smoke: all 17 primary routes at 1440px dark/comfortable and 390px light/compact (34 route checks), no document horizontal overflow. Desktop collapsed navigation, mobile drawer navigation and Escape dismissal passed.
- Screenshots in screenshots/ use the repository's synthetic demo fixtures only.
- Added backend-backed navigation regression specs in e2e/tests/navigation-design.spec.ts. The full backend-backed Playwright suite was not run locally; the browser smoke used the static demo.
- 21st.dev `check` was called for the changed Svelte components. It skips .svelte files, so it supplied no Svelte review. Validation above covers compilation and behavior; this is not a 21st automated pass.
- No production deployment was performed.

## Screenshots

![Overview, desktop dark](screenshots/desktop-dark-overview.png)
![Live Activity, desktop dark](screenshots/desktop-dark-activity.png)
![Infrastructure, desktop dark](screenshots/desktop-dark-infrastructure.png)
![Overview, phone light and compact](screenshots/mobile-light-overview.png)
![Live Activity, phone light and compact](screenshots/mobile-light-activity.png)
![Infrastructure, phone light and compact](screenshots/mobile-light-infrastructure.png)
