package config

import (
	"net/url"
	"regexp"
	"slices"
	"strings"
)

// Shield keeps out known attackers and whole countries.
type Shield struct {
	Lists []string `json:"lists"` // web addresses of lists; no traffic to or from what they name
	Block []string `json:"block"` // countries that cannot open connections to this house
	Only  []string `json:"only"`  // if set, no other country can
}

var countryRE = regexp.MustCompile(`^[a-z]{2}$`)

func (s Shield) On() bool { return len(s.Lists)+len(s.Block)+len(s.Only) > 0 }

func (s Shield) normalize() Shield {
	lower := func(l []string) []string {
		out := []string{}
		for _, c := range l {
			out = append(out, strings.ToLower(strings.TrimSpace(c)))
		}
		slices.Sort(out)
		return slices.Compact(out)
	}
	return Shield{append([]string{}, s.Lists...), lower(s.Block), lower(s.Only)}
}

func (s Shield) validate(bad func(string, ...any)) {
	seen := map[string]bool{}
	for _, l := range s.Lists {
		u, err := url.Parse(l)
		if err != nil || u.Scheme != "https" && u.Scheme != "http" || u.Host == "" || len(l) > 500 || seen[l] {
			bad("address list %q is not a web address or used twice", l)
		}
		seen[l] = true
	}
	if len(s.Lists) > 20 {
		bad("at most 20 address lists")
	}
	for _, c := range slices.Concat(s.Block, s.Only) {
		if !countryRE.MatchString(c) {
			bad("%q is not a country code", c)
		}
	}
	if len(s.Block) > 0 && len(s.Only) > 0 {
		bad("choose countries to block or countries to allow, not both")
	}
}
