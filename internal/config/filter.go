package config

import (
	"net/url"
	"slices"
	"strings"
)

// Filter refuses names of advertising, tracking and malware for every device that asks this router.
type Filter struct {
	Lists []string `json:"lists"` // addresses of block lists
	Block []string `json:"block"` // each covers everything below it
	Allow []string `json:"allow"` // exceptions, with everything below
	Free  []string `json:"free"`  // devices and networks for which nothing is refused
}

func (f Filter) On() bool { return len(f.Lists)+len(f.Block) > 0 }

func (f Filter) normalize() Filter {
	clean := func(l []string) []string {
		out := []string{}
		for _, s := range l {
			s = strings.TrimPrefix(strings.Trim(strings.ToLower(strings.TrimSpace(s)), "."), "*.")
			if !slices.Contains(out, s) {
				out = append(out, s)
			}
		}
		return out
	}
	return Filter{append([]string{}, f.Lists...), clean(f.Block), clean(f.Allow), append([]string{}, f.Free...)}
}

func (f Filter) validate(bad func(string, ...any)) {
	seen := map[string]bool{}
	for _, l := range f.Lists {
		u, err := url.Parse(l)
		if err != nil || u.Scheme != "https" && u.Scheme != "http" || u.Host == "" || len(l) > 500 || seen[l] {
			bad("block list %q is not a web address or used twice", l)
		}
		seen[l] = true
	}
	if len(f.Lists) > 30 {
		bad("at most 30 block lists")
	}
	for _, n := range slices.Concat(f.Block, f.Allow) {
		if len(n) > 200 || !domainRE.MatchString(n) {
			bad("%q is not a name that can be blocked or allowed", n)
		}
	}
	for _, n := range f.Block {
		if slices.Contains(f.Allow, n) {
			bad("%s is both blocked and allowed", n)
		}
	}
}
