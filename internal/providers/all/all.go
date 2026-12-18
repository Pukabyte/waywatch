// Package all registers every provider adapter. Import it for side effects.
package all

import (
	_ "github.com/TaakoOfficial/waywatch/internal/providers/emby"
	_ "github.com/TaakoOfficial/waywatch/internal/providers/jellyfin"
	_ "github.com/TaakoOfficial/waywatch/internal/providers/plex"
	_ "github.com/TaakoOfficial/waywatch/internal/providers/silo"
)
