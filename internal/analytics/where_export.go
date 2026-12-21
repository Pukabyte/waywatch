package analytics

// Where returns the SQL condition (and its arguments) that selects the
// finished plays of the filter on the plays table aliased as alias. It lets
// other packages build their own aggregates with the same date range and
// server scoping as the statistics.
func (f Filter) Where(alias string) (string, []any) { return f.where(alias) }
