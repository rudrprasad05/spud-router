package engine

import (
	"context"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/rudrprasad05/spud-router/internal/render"
	"github.com/vishvananda/netlink"
)

// queueRE reads lines of `tc qdisc show`, such as "qdisc htb 5d0: dev eth0 root refcnt 2 …".
var queueRE = regexp.MustCompile(`(?m)^qdisc (\S+) ([0-9a-f]+): dev (\S+) (root|ingress|clsact|parent ffff:fff1)`)

type queueState struct{ root, ingress map[string]string } // card -> "kind handle"

func queues(ctx context.Context) (queueState, error) {
	s := queueState{map[string]string{}, map[string]string{}}
	out, err := run(ctx, "", "tc", "qdisc", "show")
	if err != nil {
		return s, fmt.Errorf("read traffic queues: %s", out)
	}
	for _, m := range queueRE.FindAllStringSubmatch(out, -1) {
		if m[4] == "root" {
			s.root[m[3]] = m[1] + " " + m[2]
		} else {
			s.ingress[m[3]] = m[1]
		}
	}
	return s, nil
}

var ourQueue = fmt.Sprintf("htb %x", render.Handle)

// Queues the kernel sets up by itself. Anything else was put there by a person or program.
func isDefaultQueue(q string) bool {
	kind, handle, _ := strings.Cut(q, " ")
	switch kind {
	case "", "noqueue", "mq", "pfifo_fast":
		return true
	case "fq_codel", "fq", "pfifo", "cake", "sfq":
		return handle == "0"
	}
	return false
}

// foreignQueues explains which cards already have limits from another program.
func (e *Engine) foreignQueues(ctx context.Context, want render.Shaping) []string {
	if len(want.Root)+len(want.Ingress) == 0 {
		return nil
	}
	s, err := queues(ctx)
	if err != nil {
		return []string{"Speed limits are not available: " + err.Error()}
	}
	var out []string
	for d := range want.Root {
		if q := s.root[d]; q != ourQueue && !isDefaultQueue(q) {
			out = append(out, fmt.Sprintf("Another program already limits speeds on %s (%s). Stop it first, or remove your limits here.", d, strings.Fields(q)[0]))
		}
	}
	for d := range want.Ingress {
		if s.ingress[d] != "" && !slices.Contains(e.owned.Ingress, d) {
			out = append(out, fmt.Sprintf("Another program already handles incoming traffic on %s. Stop it first, or remove the download limit of this connection.", d))
		}
	}
	sort.Strings(out)
	return out
}

func (e *Engine) shape(ctx context.Context, r render.Resolved) error {
	want := render.Shape(r)
	if len(want.Root)+len(want.Ingress)+len(e.owned.Queues)+len(e.owned.Ingress) == 0 {
		return nil
	}
	if f := e.foreignQueues(ctx, want); len(f) > 0 {
		return fmt.Errorf("%s", strings.Join(f, " "))
	}
	s, err := queues(ctx)
	if err != nil {
		return err
	}
	if e.queued == nil {
		e.queued = map[string]string{}
	}
	// Recorded before anything is created, so a crash cannot leave an unknown queue.
	old := e.owned
	union := func(have []string, m map[string]string) []string {
		l := slices.Concat(have, slices.Collect(maps.Keys(m)))
		slices.Sort(l)
		return slices.Compact(l)
	}
	e.owned.Queues, e.owned.Ingress = union(old.Queues, want.Root), union(old.Ingress, want.Ingress)
	for _, q := range want.IFB {
		if !e.owned.hasLink(q) {
			e.owned.Links = append(e.owned.Links, q)
		}
	}
	if err := e.saveOwned(); err != nil {
		return err
	}
	batch := func(cmds string) error {
		if cmds == "" {
			return nil
		}
		if out, err := run(ctx, cmds, "tc", "-batch", "-"); err != nil {
			return fmt.Errorf("speed limits: %s", out)
		}
		return nil
	}
	for _, d := range e.owned.Queues {
		is := s.root[d] == ourQueue
		if is && want.Root[d] != "" && e.queued[d] == want.Root[d] {
			continue
		}
		cmds := want.Root[d]
		if is {
			cmds = "qdisc del dev " + d + " root\n" + cmds
		}
		if err := batch(cmds); err != nil {
			return err
		}
		e.queued[d] = want.Root[d]
	}
	for _, d := range e.owned.Ingress {
		key := "in " + d
		is := s.ingress[d] != ""
		if is && want.Ingress[d] != "" && e.queued[key] == want.Ingress[d] {
			continue
		}
		cmds := want.Ingress[d]
		if cmds != "" {
			if err := ensureIFB(want.IFB[d]); err != nil {
				return err
			}
		}
		if is {
			cmds = "qdisc del dev " + d + " ingress\n" + cmds
		}
		if err := batch(cmds); err != nil {
			return err
		}
		e.queued[key] = want.Ingress[d]
	}
	e.owned.Queues, e.owned.Ingress = union(nil, want.Root), union(nil, want.Ingress)
	if slices.Equal(old.Queues, e.owned.Queues) && slices.Equal(old.Ingress, e.owned.Ingress) {
		return nil
	}
	return e.saveOwned()
}

func ensureIFB(name string) error {
	l, err := netlink.LinkByName(name)
	if err != nil {
		a := netlink.NewLinkAttrs()
		a.Name = name
		if err := netlink.LinkAdd(&netlink.Ifb{LinkAttrs: a}); err != nil {
			return fmt.Errorf("create %s for the download limit: %w", name, err)
		}
		if l, err = netlink.LinkByName(name); err != nil {
			return err
		}
	}
	return netlink.LinkSetUp(l)
}

func (e *Engine) shapeDrift(ctx context.Context, r render.Resolved) string {
	want := render.Shape(r)
	if len(want.Root)+len(want.Ingress) == 0 {
		return ""
	}
	s, err := queues(ctx)
	if err != nil {
		return ""
	}
	for d := range want.Root {
		if s.root[d] != ourQueue {
			return "the speed limits on " + d + " were removed by another program"
		}
	}
	for d := range want.Ingress {
		if s.ingress[d] == "" {
			return "the download limit on " + d + " was removed by another program"
		}
	}
	return ""
}
