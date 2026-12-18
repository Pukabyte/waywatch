package events

// TopicCDNComparison is published by internal/diagnostics after every stored
// endpoint group comparison (manual or scheduled). The payload is a
// diagnostics.ComparisonEvent with the group's recent runs; Event.ServerID is
// the group's media server. It feeds the CDN degradation notification
// trigger and the automated rule condition, and is never forwarded to
// browsers.
const TopicCDNComparison = "cdn.comparison"
