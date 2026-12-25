package chart

// Comparison is what a chart shows beside its usual series.
type Comparison struct {
	Series
	Slots   []string // what each slot is called for this series
	Changes []string // the change since then in words, or empty for none
}

// ShowCompared replaces the data with a single series and an earlier one. Bars go
// beside each other.
func (c *Chart) ShowCompared(slots []Slot, now Series, before Comparison, empty string) {
	c.Show(slots, []Series{before.Series, now}, nil, empty)
	c.before = &before
}
