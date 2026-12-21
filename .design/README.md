# UI references and scope

This pass adapts layout ideas found through the authenticated 21st.dev MCP. Waywatch remains a Svelte app using its existing components, theme tokens, Tailwind utilities and icons; no React dependency or external stylesheet is introduced.

References:
- [Dashboard Shell](https://21st.dev/@isaiahbjork/components/app-dashboard-shell): grouped sidebar navigation, clear application header, responsive drawer, and consistent panel hierarchy. Structural inspiration only; reference implementation is React.
- [Usage Dashboard](https://21st.dev/@mohammadshehadeh/components/usage-dashboard): compact panel sections, aligned resource labels and tabular values. Structural inspiration; the retrieved reference credits Mohammad Shehadeh / Hirael (MIT).

Scope: app-wide shell, shared headers/statistics/chart panels/dialogs/notices/empty states, sign-in, and targeted Overview/Live Activity/Infrastructure polish. Existing permission checks, navigation targets, widget arrangement, stream controls and data sources remain in place. Dark/light themes, accent choices and compact density continue to use existing tokens. No custom CSS or new dependencies.
