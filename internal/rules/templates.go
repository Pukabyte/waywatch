package rules

// Template is a read-only rule preset the administrator can pick in the
// Rules editor and customise before saving. A template is only ever a
// starting point: choosing one fills the form and nothing is created until
// the administrator saves it, and a saved rule always starts in dry-run mode.
//
// Every template is notify-only. Conditions that could also message or stop
// streams are described in Notes so the administrator can add those actions
// on purpose, which then needs the enforcement opt-in described in
// docs/rules.md. Templates carry no notification channels: the
// administrator picks them, because a notify action cannot be saved without.
type Template struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Category    string `json:"category"` // sharing, playback, server
	Description string `json:"description"`
	// Notes are practical hints for customising the preset.
	Notes string    `json:"notes,omitempty"`
	Rule  RuleInput `json:"rule"`
}

var notifyOnly = []Action{{Kind: ActNotify}}

func newTemplate(id, name, category, description, notes string, in RuleInput) Template {
	in.Name = name
	in.Description = description
	in.Actions = notifyOnly
	in.Enforce = false
	return Template{ID: id, Name: name, Category: category, Description: description, Notes: notes, Rule: in}
}

func intp(v int) *int { return &v }

var templates = []Template{
	newTemplate("sharing-score", "Alert on account sharing signals", "sharing",
		"Sends a notification when an account's sharing score reaches 60 of 100: many different IP addresses and devices in the last 7 days, or several addresses streaming at once. The score only orders accounts for a person to review. It is not proof of account sharing.",
		"Open the test panel and run a replay first to see which accounts score high on your own history. Raise the score if households with many devices show up. Needs a server that reports client addresses.",
		RuleInput{Condition: CondSharingScore, Params: Params{"min_score": 60, "window_minutes": 10080}, CooldownSeconds: intp(24 * 3600)}),
	newTemplate("many-addresses", "Alert on many IP addresses for one account", "sharing",
		"Sends a notification when one account plays from more than 3 different IP addresses within 24 hours. VPNs, mobile networks and travel produce the same pattern, so treat it as something to look at.",
		"Add household or VPN ranges under exceptions, or lengthen the window.",
		RuleInput{Condition: CondDistinctAddresses, Params: Params{"max_addresses": 3, "window_minutes": 1440}, CooldownSeconds: intp(24 * 3600)}),
	newTemplate("simultaneous-addresses", "Alert on simultaneous streams from different addresses", "sharing",
		"Sends a notification when one account is streaming from more than one IP address at the same moment.",
		"Combine linked accounts to count a person's accounts together.",
		RuleInput{Condition: CondConcurrentAddresses, Params: Params{"max_addresses": 1}, HoldSeconds: 120, CooldownSeconds: intp(3600)}),
	newTemplate("many-devices", "Alert when an account uses many devices", "sharing",
		"Sends a notification when one account plays from more than 5 different devices within 7 days. For a notification each time a device is first seen, use the New device detected trigger in Notifications instead.",
		"Raise the limit for households that replace phones or use many browsers.",
		RuleInput{Condition: CondDistinctDevices, Params: Params{"max_devices": 5, "window_minutes": 10080}, CooldownSeconds: intp(24 * 3600)}),
	newTemplate("many-plays", "Alert on unusually many plays in a day", "sharing",
		"Sends a notification when one account starts more than 200 videos within 24 hours, including ones watched for 0 seconds. That is one every 7 minutes, day and night, so it usually means a script is opening titles to index or download the library.",
		"Test now lists the accounts over the limit in the last 24 hours. On Silo, Plex and Emby, turn on the scheduled history import so very short attempts are counted too. Music is left out because short tracks add up quickly.",
		RuleInput{Condition: CondManyPlays, Params: Params{"max_plays": 200, "window_minutes": 1440}, CooldownSeconds: intp(24 * 3600),
			Filters: Filters{ItemTypes: []string{"movie", "episode", "video"}}}),
	newTemplate("many-plays-hour", "Alert on a burst of plays within an hour", "sharing",
		"Sends a notification when one account starts more than 60 videos within an hour, including ones watched for 0 seconds: more than one a minute.",
		"Finds a script within the hour instead of at the end of the day. Someone looking for something to watch can start a dozen titles, so keep the limit well above that.",
		RuleInput{Condition: CondManyPlays, Params: Params{"max_plays": 60, "window_minutes": 60}, CooldownSeconds: intp(6 * 3600),
			Filters: Filters{ItemTypes: []string{"movie", "episode", "video"}}}),
	newTemplate("disabled-address", "Alert when a new account plays from a disabled account's address", "sharing",
		"Sends a notification when an account first seen in the last 30 days plays from an IP address that a disabled account used in the last 180 days, as when someone who was banned returns with a new account.",
		"Disable accounts instead of deleting them: a deleted account cannot be told from an active one. Test now lists the accounts that match today. Family members and people on the same VPN match too.",
		RuleInput{Condition: CondDisabledAddress, Params: Params{"new_within_days": 30, "window_days": 180}, CooldownSeconds: intp(7 * 24 * 3600)}),
	newTemplate("shared-address", "Alert on many people behind one address", "sharing",
		"Sends a notification when more than 4 different people play from one IP address within 30 days. Families, dormitories, mobile networks and VPNs produce the same pattern, so treat it as something to look at.",
		"Link the accounts of one person so they count once, and add known shared networks under exceptions.",
		RuleInput{Condition: CondSharedAddress, Params: Params{"max_people": 4, "window_days": 30}, CooldownSeconds: intp(7 * 24 * 3600)}),
	newTemplate("concurrent-streams", "Limit concurrent streams per user", "playback",
		"Sends a notification when a user has more than 2 streams at the same time for 2 minutes. It only notifies; to also message the viewer or stop the newest streams, add that action in the editor.",
		"Add admin accounts under exceptions. Combine linked accounts to count a person across servers.",
		RuleInput{Condition: CondConcurrentStreams, Params: Params{"max_streams": 2, "include_paused": true, "across_linked": false}, HoldSeconds: 120, CooldownSeconds: intp(1800),
			Exceptions: Exceptions{Users: []string{"admin"}}}),
	newTemplate("repeated-transcoding", "Alert on repeated transcoding by one user", "playback",
		"Sends a notification when one user causes 3 or more transcoded plays within an hour, which usually means a client or setting that forces transcoding.",
		"Count per client app to find the one app responsible, or filter by transcode reason.",
		RuleInput{Condition: CondRepeatedTranscoding, Params: Params{"min_plays": 3, "window_minutes": 60, "per": "user"}, CooldownSeconds: intp(3600)}),
	newTemplate("transcode-load", "Alert when a server transcodes too much", "server",
		"Sends a notification when a server has more than 3 transcodes at once for 2 minutes. It counts every transcode; to watch only 4K ones use the 4K transcode templates.",
		"Set the limit to what your hardware can carry. Add stop only if you accept ending streams automatically.",
		RuleInput{Condition: CondServerTranscodes, Params: Params{"max_transcodes": 3, "include_paused": true}, HoldSeconds: 120, CooldownSeconds: intp(900)}),
	newTemplate("transcode-4k", "Alert on 4K transcodes", "playback",
		"Sends a notification when someone starts a transcoded stream of a 4K file (video height of 2000 pixels or more) and keeps it running for 30 seconds. 4K transcodes are the most expensive streams a server can be asked to do.",
		"Use the test panel to replay your own history first. Message and stop are available on this condition; add them only on purpose, and tell your users first.",
		RuleInput{Condition: CondStreamResolution, Params: Params{"min_height": 2000, "measure": "source", "method": "transcode", "include_paused": true}, HoldSeconds: 30, CooldownSeconds: intp(3600)}),
	newTemplate("transcode-4k-excluding-admins", "Alert on 4K transcodes, except admins", "playback",
		"The same as Alert on 4K transcodes, but streams of the users named under exceptions are left out so your own accounts do not trigger it. The preset names an account called admin; replace it with your own.",
		"Replace admin with the media accounts to leave out. Names are matched without regard to case.",
		RuleInput{Condition: CondStreamResolution, Params: Params{"min_height": 2000, "measure": "source", "method": "transcode", "include_paused": true}, HoldSeconds: 30, CooldownSeconds: intp(3600),
			Exceptions: Exceptions{Users: []string{"admin"}}}),
	newTemplate("new-device", "Alert on a new device", "playback",
		"Sends a notification when a device plays for the first time on a server, using the same definition of new as the New device detected trigger: a device id Waywatch had not seen before.",
		"Combine it with filters or exceptions (for example a specific server or user). A device is only reported while it plays within an hour of first being seen; widen the window if needed.",
		RuleInput{Condition: CondNewDevice, Params: Params{"window_minutes": 60}, CooldownSeconds: intp(24 * 3600)}),
	newTemplate("bandwidth-exhausted", "Alert when a server's bandwidth is exhausted", "server",
		"Sends a notification when the estimated streaming bitrate of a server stays above 100 Mbit/s for 2 minutes. The figure is the sum of the bitrates the server reports, an estimate and not a measurement.",
		"Set the limit to your upload speed (or a little under it).",
		RuleInput{Condition: CondServerBandwidth, Params: Params{"max_mbps": 100}, HoldSeconds: 120, CooldownSeconds: intp(900)}),
	newTemplate("server-offline", "Alert when a server is offline", "server",
		"Sends a notification when Waywatch cannot reach a server for 10 minutes.",
		"",
		RuleInput{Condition: CondServerOffline, Params: Params{"offline_minutes": 10}, CooldownSeconds: intp(3600)}),
}

// Templates returns the built-in rule presets. The result is a copy.
func Templates() []Template {
	out := make([]Template, len(templates))
	copy(out, templates)
	return out
}
