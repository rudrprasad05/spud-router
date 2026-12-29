// Package wan watches the internet connections and decides which one the house uses.
package wan

// Health is what the decision needs to know about one connection.
type Health struct {
	Name     string
	Ready    bool // has a link, an address and a gateway
	Internet bool // answers from the internet arrive
	Slow     bool // below the owner's minimum speed
	Over     bool // its data plan is used up
	Stop     bool // and must then not be used at all
	Held     bool // came back a moment ago and has to prove itself first
}

// Choose picks the connection to use. l is in priority order. A connection picked by hand wins
// as long as it works. Working beats fast, and fast beats having data left.
// A connection that keeps failing is held back longer each time, so the house does not jump
// between two lines all day.
func Choose(l []Health, pinned, current string) string {
	usable := func(h Health) bool { return h.Ready && h.Internet && !(h.Over && h.Stop) }
	first := func(ok func(Health) bool) string {
		for _, h := range l {
			if ok(h) {
				return h.Name
			}
		}
		return ""
	}
	for _, ok := range []func(Health) bool{
		func(h Health) bool { return usable(h) && h.Name == pinned },
		func(h Health) bool { return usable(h) && !h.Over && !h.Slow && (!h.Held || h.Name == current) },
		func(h Health) bool { return usable(h) && !h.Over && !h.Slow },
		func(h Health) bool { return usable(h) && !h.Over && (!h.Held || h.Name == current) },
		func(h Health) bool { return usable(h) && !h.Over },
		func(h Health) bool { return usable(h) },
		// Nothing works: stay, so a short outage of everything does not cause jumping around.
		func(h Health) bool { return h.Ready && h.Name == current },
		func(h Health) bool { return h.Ready },
	} {
		if n := first(ok); n != "" {
			return n
		}
	}
	return ""
}
