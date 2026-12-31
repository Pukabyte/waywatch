// Package dashboard stores Overview dashboard layouts: one per Waywatch
// account plus an optional administrator default, validated against the
// widget catalog before they are written.
//
// The catalog lists the widget types the web UI can render, the sizes each
// one supports and the settings it accepts. The UI keeps the same catalog in
// frontend/src/lib/dashboard/catalog.json; a test keeps the two identical.
package dashboard

// Widget sizes: the share of a row a widget takes on wide screens. Phones
// always stack widgets in one column.
const (
	SizeSmall  = "s"  // a quarter of the row
	SizeMedium = "m"  // half
	SizeLarge  = "l"  // three quarters
	SizeFull   = "xl" // the whole row
)

// Setting types.
const (
	SettingEnum   = "enum"   // one of Values
	SettingInt    = "int"    // an integer from Min to Max
	SettingServer = "server" // a media server id; absent means "follow the page's server filter"
)

// Setting describes one per-widget setting.
type Setting struct {
	Type   string   `json:"type"`
	Values []string `json:"values,omitempty"`
	Min    int      `json:"min,omitempty"`
	Max    int      `json:"max,omitempty"`
}

// WidgetSpec is what the server accepts for one widget type.
type WidgetSpec struct {
	Sizes    []string           `json:"sizes"`
	Settings map[string]Setting `json:"settings"`
}

// CatalogDoc is the complete catalog with the layout limits.
type CatalogDoc struct {
	Version    int                   `json:"version"`
	MaxWidgets int                   `json:"max_widgets"`
	MaxBytes   int                   `json:"max_bytes"`
	Sizes      []string              `json:"sizes"`
	Widgets    map[string]WidgetSpec `json:"widgets"`
}

// Layout limits.
const (
	LayoutVersion = 1
	MaxWidgets    = 40
	// MaxBytes bounds the stored JSON. A full layout of 40 widgets with every
	// setting is well under half of this.
	MaxBytes = 16 << 10
)

var (
	server   = Setting{Type: SettingServer}
	statDays = Setting{Type: SettingEnum, Values: []string{"7d", "30d", "90d"}}
	topN     = Setting{Type: SettingInt, Min: 3, Max: 20}
)

// Catalog is the widget catalog. Keep it identical to
// frontend/src/lib/dashboard/catalog.json.
var Catalog = CatalogDoc{
	Version:    LayoutVersion,
	MaxWidgets: MaxWidgets,
	MaxBytes:   MaxBytes,
	Sizes:      []string{SizeSmall, SizeMedium, SizeLarge, SizeFull},
	Widgets: map[string]WidgetSpec{
		// Live activity (from the live stream; no requests of their own).
		"active-streams":   {Sizes: []string{SizeSmall, SizeMedium}, Settings: map[string]Setting{"server": server}},
		"unique-viewers":   {Sizes: []string{SizeSmall, SizeMedium}, Settings: map[string]Setting{"server": server}},
		"playback-methods": {Sizes: []string{SizeSmall, SizeMedium, SizeLarge}, Settings: map[string]Setting{"server": server}},
		"bandwidth":        {Sizes: []string{SizeSmall, SizeMedium}, Settings: map[string]Setting{"server": server}},
		"now-playing":      {Sizes: []string{SizeMedium, SizeLarge, SizeFull}, Settings: map[string]Setting{"server": server, "limit": topN}},
		"stream-slots":     {Sizes: []string{SizeMedium, SizeLarge, SizeFull}, Settings: map[string]Setting{"server": server, "limit": topN}},
		"live-events":      {Sizes: []string{SizeSmall, SizeMedium, SizeLarge}, Settings: map[string]Setting{"server": server, "limit": topN}},
		"server-status":    {Sizes: []string{SizeSmall, SizeMedium, SizeLarge}, Settings: map[string]Setting{}},

		// History and statistics.
		"recent-plays": {Sizes: []string{SizeSmall, SizeMedium, SizeLarge, SizeFull}, Settings: map[string]Setting{"server": server, "limit": topN}},
		"plays-trend": {Sizes: []string{SizeMedium, SizeLarge, SizeFull}, Settings: map[string]Setting{"server": server, "range": statDays,
			"metric": {Type: SettingEnum, Values: []string{"plays", "watch_time"}}}},
		"top-media": {Sizes: []string{SizeSmall, SizeMedium, SizeLarge}, Settings: map[string]Setting{"server": server, "range": statDays, "limit": topN,
			"kind": {Type: SettingEnum, Values: []string{"movie", "show"}},
			"rank": {Type: SettingEnum, Values: []string{"watch_time", "plays", "viewers"}}}},
		"top-users":    {Sizes: []string{SizeSmall, SizeMedium, SizeLarge}, Settings: map[string]Setting{"server": server, "range": statDays, "limit": topN}},
		"method-share": {Sizes: []string{SizeSmall, SizeMedium, SizeLarge}, Settings: map[string]Setting{"server": server, "range": statDays}},

		// Operations.
		"open-incidents": {Sizes: []string{SizeSmall, SizeMedium, SizeLarge, SizeFull}, Settings: map[string]Setting{"server": server, "limit": topN}},
		"uptime": {Sizes: []string{SizeSmall, SizeMedium, SizeLarge, SizeFull}, Settings: map[string]Setting{"server": server,
			"window": {Type: SettingEnum, Values: []string{"24h", "7d", "30d", "90d"}}}},
		"agent-hosts":  {Sizes: []string{SizeSmall, SizeMedium, SizeLarge, SizeFull}, Settings: map[string]Setting{}},
		"integrations": {Sizes: []string{SizeSmall, SizeMedium, SizeLarge}, Settings: map[string]Setting{}},
		"inbox": {Sizes: []string{SizeSmall, SizeMedium, SizeLarge}, Settings: map[string]Setting{"limit": topN,
			"show": {Type: SettingEnum, Values: []string{"all", "unread"}}}},
	},
}
