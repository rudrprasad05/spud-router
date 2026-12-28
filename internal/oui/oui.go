// Package oui names the maker of a network card from its hardware address.
// The data comes from the public IEEE registry (scripts/oui.py regenerates it).
package oui

import (
	"bufio"
	"bytes"
	"compress/gzip"
	_ "embed"
	"strconv"
	"strings"
	"sync"
)

//go:embed oui.txt.gz
var data []byte

var load = sync.OnceValue(func() map[string]string {
	m := map[string]string{}
	z, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return m
	}
	for s := bufio.NewScanner(z); s.Scan(); {
		if l := s.Text(); len(l) > 6 {
			m[l[:6]] = l[6:]
		}
	}
	return m
})

// Randomized reports a locally administered address, as phones use for privacy.
func Randomized(mac string) bool {
	if len(mac) < 2 {
		return false
	}
	n, err := strconv.ParseUint(mac[:2], 16, 8)
	return err == nil && n&2 != 0
}

func Vendor(mac string) string {
	k := strings.ReplaceAll(mac, ":", "")
	if len(k) < 6 {
		return ""
	}
	return load()[strings.ToLower(k[:6])]
}
