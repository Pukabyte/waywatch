//go:build race

package analytics

// raceEnabled is true when the tests run with the race detector, which makes
// database-heavy tests many times slower.
const raceEnabled = true
