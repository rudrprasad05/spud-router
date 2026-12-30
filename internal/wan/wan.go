package wan

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/rudrprasad05/spud-router/internal/config"
	"github.com/rudrprasad05/spud-router/internal/engine"
	"github.com/rudrprasad05/spud-router/internal/events"
	"github.com/rudrprasad05/spud-router/internal/monitor"
	"github.com/rudrprasad05/spud-router/internal/netstate"
	"github.com/rudrprasad05/spud-router/internal/render"
	"github.com/rudrprasad05/spud-router/internal/usage"
)

const (
	Tick = 3 * time.Second

	standbyEvery = 9 * time.Second // spares data on a metered spare connection
	webEvery     = time.Minute
	webWorried   = 9 * time.Second
	failAfter    = 2 // rounds without an answer
	backAfter    = 5 // good rounds before a connection is trusted again

	speedEvery   = 30 * time.Minute // when nothing else proved the speed
	speedWorried = 2 * time.Minute  // when the line looks bad
	speedSlow    = 10 * time.Minute // while it is known to be slow
	speedConfirm = 15 * time.Second // one bad result may be chance
	speedMax     = 10_000_000       // bytes one automatic test may use
	speedDaily   = 200_000_000      // bytes all automatic tests of a line may use in a day

	portalAfter = 2 // answers from the provider in a row
	holdStep    = time.Minute
	holdMax     = 30 * time.Minute
	forgetAfter = 6 * time.Hour // failures older than this no longer count
)

// Status is one internet connection as the panel shows it. Speeds are in kbit/s.
type Status struct {
	MAC       string `json:"mac"`
	Name      string `json:"name"`
	Interface string `json:"interface"`
	Active    bool   `json:"active"`
	Pinned    bool   `json:"pinned"`
	Connected bool   `json:"connected"`
	Internet  bool   `json:"internet"`
	Why       string `json:"why"`
	Slow      bool   `json:"slow"`
	Down      int    `json:"down"`
	Up        int    `json:"up"`
	TestedAt  int64  `json:"testedAt"`
	Used      uint64 `json:"used"`
	Plan      uint64 `json:"plan"` // bytes; 0 is unlimited
	ResetsAt  int64  `json:"resetsAt"`
	Over      bool   `json:"over"`
}

type link struct {
	seen     bool
	internet bool
	why      string
	good     int
	bad      int
	webBad   int
	portal   int
	downs    []time.Time // recent failures
	held     time.Time   // not used again before this moment, if another line works
	nextPing time.Time
	nextWeb  time.Time

	slow      bool
	strikes   int // results that disagree with slow
	nextSpeed time.Time
	slowRuns  int // tests in a row that found it slow
	day       int // day of the year that spent counts for
	spent     int64
	proven    time.Time // last time the minimum speed was seen
	down, up  int
	tested    time.Time

	best float64 // lowest round trip seen
	bads []bool  // recent rounds that looked congested

	rx   uint64
	rxAt time.Time
}

type Manager struct {
	Settings Settings
	Engine   *engine.Engine
	Monitor  *monitor.Monitor
	Usage    *usage.Store
	Log      *events.Log
	Devices  func(id string) []string
	Known    func() []string
	Switched func() // called after the internet moved to another line

	mu      sync.Mutex
	path    string
	pinned  string
	pauses  map[string]int64 // target: until when, or 0 until the owner resumes it
	links   map[string]*link
	status  []Status
	testing sync.Mutex
	kick    chan struct{}
}

func New(dir string) *Manager {
	m := &Manager{path: filepath.Join(dir, "wan.json"), pauses: map[string]int64{}, links: map[string]*link{}, status: []Status{}, kick: make(chan struct{}, 1)}
	var s saved
	if b, err := os.ReadFile(m.path); err == nil && json.Unmarshal(b, &s) == nil {
		m.pinned = s.Pinned
		if s.Pauses != nil {
			m.pauses = s.Pauses
		}
	}
	return m
}

type saved struct {
	Pinned string           `json:"pinned"`
	Pauses map[string]int64 `json:"pauses"`
}

// Pause cuts a device or network off from the internet right now: until a time, or with zero
// until it is resumed. A schedule that applies keeps its own effect.
func (m *Manager) Pause(target string, until int64, on bool) error {
	m.mu.Lock()
	old, had := m.pauses[target]
	if on {
		m.pauses[target] = until
	} else {
		delete(m.pauses, target)
	}
	if err := events.WriteJSON(m.path, saved{m.pinned, m.pauses}); err != nil {
		if delete(m.pauses, target); had {
			m.pauses[target] = old
		}
		m.mu.Unlock()
		return err
	}
	m.mu.Unlock()
	m.refresh()
	return nil
}

// refresh applies pauses and accepted devices at once instead of at the next round.
func (m *Manager) refresh() {
	c := m.Engine.Active()
	if ifs, err := netstate.List(c); err == nil {
		m.decide(c, cards(c, ifs), ifs)
	}
	m.Kick()
}

// Refresh is called after the owner accepted or refused a device.
func (m *Manager) Refresh() { m.refresh() }

// Pauses returns what the owner paused by hand, and everything that is cut off now.
func (m *Manager) Pauses() (map[string]int64, []string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return maps.Clone(m.pauses), append([]string{}, m.Engine.Live().Paused...)
}

func (m *Manager) Run(ctx context.Context) {
	t := time.NewTicker(Tick)
	defer t.Stop()
	for {
		m.round(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-m.kick:
		}
	}
}

// Kick asks for a new decision now, for example after a cable was pulled.
func (m *Manager) Kick() {
	select {
	case m.kick <- struct{}{}:
	default:
	}
}

func (m *Manager) Status() []Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]Status{}, m.status...)
}

type card struct {
	WAN       config.WAN
	Interface netstate.Interface
	ready     bool
}

func (c card) label() string { return cmp.Or(c.WAN.Name, c.Interface.Name) }

func cards(c config.Config, ifs []netstate.Interface) []card {
	var out []card
	add := func(w config.WAN, i netstate.Interface) {
		out = append(out, card{w, i, i.Up && len(i.Addresses) > 0 && i.HasDefault})
	}
	byMAC := map[string]netstate.Interface{}
	for _, i := range ifs {
		if i.Physical() {
			byMAC[i.MAC] = i
		}
	}
	for _, w := range c.Links() {
		add(w, byMAC[w.MAC])
	}
	if len(out) == 0 { // no roles yet: show what the host uses
		for _, i := range ifs {
			if i.Physical() && i.Role == config.RoleWAN {
				add(config.WAN{MAC: i.MAC, ResetDay: 1}, i)
			}
		}
	}
	return out
}

func (m *Manager) round(ctx context.Context) {
	c := m.Engine.Active()
	ifs, err := netstate.List(c)
	if err != nil {
		return
	}
	now, loc := time.Now(), c.Location()
	list := cards(c, ifs)
	managed := c.Mode == config.ModeManaged
	current := engine.ActiveInterface(m.Engine.Live(), managed, ifs)

	m.mu.Lock()
	healthy := false
	for _, k := range list {
		l := m.links[k.WAN.MAC]
		healthy = healthy || k.Interface.Name == current && l != nil && l.internet && l.bad == 0
	}
	var wg sync.WaitGroup
	for _, k := range list {
		if m.links[k.WAN.MAC] == nil {
			m.links[k.WAN.MAC] = &link{internet: true}
		}
		l := m.links[k.WAN.MAC]
		if !k.ready {
			if l.seen && l.internet {
				l.downs = append(l.downs, now)
			}
			*l = link{down: l.down, up: l.up, tested: l.tested, downs: l.downs, day: l.day, spent: l.spent, why: "no connection"}
			continue
		}
		if !l.seen { // trusted until proven otherwise, so a start never causes a switch
			l.seen, l.internet, l.why = true, l.why == "", ""
			if len(l.downs) > 0 {
				l.hold(now, c.FailbackMinutes)
			}
			l.proven = now
		}
		l.sample(k, now)
		if k.Interface.Name != current && healthy && l.internet && now.Before(l.nextPing) {
			continue
		}
		l.nextPing = now.Add(standbyEvery - Tick/2)
		wg.Go(func() { m.check(ctx, k, l, c.FailbackMinutes) })
	}
	m.mu.Unlock()
	wg.Wait()

	for _, k := range list {
		if k.Interface.Index > 0 {
			m.Usage.Card(k.WAN.MAC, usage.Bytes{Down: k.Interface.RxBytes, Up: k.Interface.TxBytes}, loc)
		}
	}
	m.decide(c, list, ifs)
	if managed {
		m.speed(ctx, list)
	}
}

// sample uses the traffic of the house as a free speed test.
func (l *link) sample(k card, now time.Time) {
	if dt := now.Sub(l.rxAt).Seconds(); dt > 1 && k.Interface.RxBytes >= l.rx && !l.rxAt.IsZero() {
		if kbit := float64(k.Interface.RxBytes-l.rx) * 8 / 1000 / dt; k.WAN.MinDown > 0 && kbit >= float64(k.WAN.MinDown) {
			l.proven, l.slow, l.strikes = now, false, 0
		}
	}
	l.rx, l.rxAt = k.Interface.RxBytes, now
}

// hold keeps a connection that just came back in reserve: longer after every recent failure,
// and never shorter than the owner asked for.
func (l *link) hold(now time.Time, minutes int) {
	l.downs = slices.DeleteFunc(l.downs, func(t time.Time) bool { return now.Sub(t) > forgetAfter })
	wait := time.Duration(0)
	if n := len(l.downs); n > 1 { // the first failure costs nothing extra
		wait = min(holdStep<<min(n-2, 10), holdMax)
	}
	l.held = now.Add(max(wait, time.Duration(minutes)*time.Minute))
}

func (m *Manager) check(ctx context.Context, k card, l *link, failback int) {
	name, now := k.Interface.Name, time.Now()
	answered, ms := len(m.Settings.Ping) == 0, 0.0
	for _, t := range m.Settings.Ping {
		v, err := m.Monitor.Probe(name, t)
		if err == nil {
			answered, ms = true, v
			break
		}
	}
	m.mu.Lock()
	if answered {
		l.good, l.bad = l.good+1, 0
	} else {
		l.good, l.bad = 0, l.bad+1
	}
	l.congested(answered, ms)
	ask := len(m.Settings.Check) > 0 && (now.After(l.nextWeb) || l.bad == failAfter)
	m.mu.Unlock()
	var err error
	if ask {
		err = web(ctx, name, m.Settings.Check)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if ask {
		l.nextWeb = now.Add(webEvery)
		if err != nil {
			l.webBad++
		} else {
			l.webBad = 0
		}
		if errors.Is(err, errPortal) {
			l.portal++
		} else {
			l.portal = 0
		}
		if err != nil || !l.internet || l.bad > 0 {
			l.nextWeb = now.Add(webWorried)
		}
	}
	web, was := len(m.Settings.Check) > 0, l.internet
	switch {
	case l.portal >= portalAfter:
		l.internet, l.why = false, errPortal.Error()
	case l.bad >= failAfter && (!web || l.webBad > 0):
		l.internet, l.why = false, "no answer from the internet"
	case web && l.webBad >= 3:
		l.internet, l.why = false, "pings pass, but web connections fail"
	case !l.internet && l.webBad == 0 && (l.good >= backAfter || web && ask && err == nil && l.good == 0):
		l.internet, l.why = true, ""
	}
	switch {
	case was && !l.internet:
		l.downs = append(l.downs, now)
	case !was && l.internet:
		l.hold(now, failback)
	}
}

// congested notes whether a round suggests an overloaded or throttled line.
func (l *link) congested(answered bool, ms float64) {
	if answered && ms > 0 && (l.best == 0 || ms < l.best) {
		l.best = ms
	}
	l.bads = append(l.bads, !answered || ms > max(4*l.best, l.best+200))
	if len(l.bads) > 10 {
		l.bads = l.bads[1:]
	}
}

func (l *link) worried() bool {
	n := 0
	for _, b := range l.bads {
		if b {
			n++
		}
	}
	return n >= 2
}

// PlanOwner is the connection whose data plan covers w: itself, or the one it shares with.
func PlanOwner(c config.Config, w config.WAN) config.WAN {
	for _, o := range c.WANs {
		if w.SharesWith != "" && o.MAC == w.SharesWith {
			return o
		}
	}
	return w
}

func (m *Manager) decide(c config.Config, list []card, ifs []netstate.Interface) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now, loc := time.Now(), c.Location()
	managed := c.Mode == config.ModeManaged
	old := m.Engine.Live()
	current := engine.ActiveInterface(old, managed, ifs)
	var health []Health
	status := []Status{}
	rt := render.Runtime{Usable: []string{}, Stopped: []string{}, Paused: []string{}, Devices: map[string][]string{}}
	pinned := ""
	for _, k := range list {
		l := m.links[k.WAN.MAC]
		if l == nil {
			return
		}
		owner := PlanOwner(c, k.WAN)
		used, next := m.Usage.Used(k.WAN.MAC, owner.ResetDay, loc)
		for _, o := range c.WANs {
			if o.MAC != k.WAN.MAC && (o.MAC == owner.MAC || o.SharesWith == owner.MAC) {
				more, _ := m.Usage.Used(o.MAC, owner.ResetDay, loc)
				used += more
			}
		}
		k.WAN.DataGB, k.WAN.AtLimit = owner.DataGB, owner.AtLimit
		plan := uint64(k.WAN.DataGB) * 1_000_000_000
		s := Status{MAC: k.WAN.MAC, Name: cmp.Or(k.label(), k.WAN.MAC), Interface: k.Interface.Name, Connected: k.ready, Internet: k.ready && l.internet,
			Why: l.why, Slow: l.slow && k.WAN.MinDown > 0, Down: l.down, Up: l.up, Pinned: k.WAN.MAC == m.pinned,
			Used: used, Plan: plan, ResetsAt: next.Unix(), Over: plan > 0 && used >= plan}
		if !l.tested.IsZero() {
			s.TestedAt = l.tested.Unix()
		}
		if s.Pinned {
			pinned = k.Interface.Name
		}
		status = append(status, s)
		stop := k.WAN.AtLimit == config.AtLimitStop
		if k.Interface.Name == "" {
			continue
		}
		if s.Internet {
			rt.Usable = append(rt.Usable, k.Interface.Name)
		}
		if s.Over && stop {
			rt.Stopped = append(rt.Stopped, k.Interface.Name)
		}
		health = append(health, Health{Name: k.Interface.Name, Ready: s.Connected, Internet: s.Internet, Slow: s.Slow, Over: s.Over, Stop: stop, Held: now.Before(l.held)})
	}
	if len(c.Tunnels) > 0 {
		for path, s := range m.Engine.Tunnels(context.Background()) {
			for _, t := range c.Tunnels {
				if t.Path() == path && s.Alive() {
					rt.Usable = append(rt.Usable, render.TunnelName(t))
				}
			}
		}
		slices.Sort(rt.Usable)
	}
	if managed {
		rt.Active = Choose(health, pinned, current)
		if rt.Active != current && rt.Active != "" {
			m.announce(status, current, rt.Active)
			if m.Switched != nil {
				m.Switched()
			}
		}
		current = cmp.Or(rt.Active, current)
	}
	for i := range status {
		status[i].Active = status[i].Interface != "" && status[i].Interface == current
	}
	m.status = status

	for _, s := range c.Schedules {
		if s.ActiveAt(now.In(loc)) {
			rt.Paused = append(rt.Paused, s.Targets...)
		}
	}
	for t, until := range m.pauses {
		if until != 0 && now.Unix() >= until {
			delete(m.pauses, t) // the file follows at the next change; the time in it has passed
			continue
		}
		rt.Paused = append(rt.Paused, t)
	}
	if c.AskNew && m.Known != nil {
		rt.Known = m.Known()
	}
	slices.Sort(rt.Paused)
	rt.Paused = slices.Compact(rt.Paused)
	want := func(t string) {
		if kind, id := config.Target(t); kind == "device" {
			if ips := m.Devices(id); len(ips) > 0 {
				rt.Devices[id] = ips
			}
		}
	}
	for _, l := range c.Limits {
		want(l.Target)
	}
	for _, s := range c.Schedules {
		for _, t := range s.Targets {
			want(t)
		}
	}
	for t := range m.pauses {
		want(t)
	}
	m.changes(old, rt, status)
	if err := m.Engine.SetLive(rt); err != nil {
		m.Engine.Reconcile(true) // puts everything back, or reports why not
	}
}

func (m *Manager) announce(l []Status, from, to string) {
	name, why := to, "it has the highest priority"
	for _, s := range l {
		if s.Interface == to {
			name = s.Name
			if s.Pinned {
				why = "chosen by hand"
			}
		}
	}
	for _, s := range l {
		if s.Interface == from && from != "" {
			switch {
			case !s.Connected:
				why = s.Name + " is not connected"
			case !s.Internet:
				why = s.Name + " has no internet: " + s.Why
			case s.Over:
				why = "the data plan of " + s.Name + " is used up"
			case s.Slow:
				why = s.Name + " is below its minimum speed"
			}
		}
	}
	m.Log.Add("warning", "internet", fmt.Sprintf("Internet now runs through %s: %s.", name, why))
}

func (m *Manager) changes(old, now render.Runtime, l []Status) {
	for _, s := range now.Stopped {
		if !slices.Contains(old.Stopped, s) {
			for _, x := range l {
				if x.Interface == s {
					m.Log.Add("warning", "internet", "The data plan of "+x.Name+" is used up. Home devices can no longer use it.")
				}
			}
		}
	}
	if !slices.Equal(old.Paused, now.Paused) {
		text := fmt.Sprintf("Internet is paused for %d devices or networks.", len(now.Paused))
		switch len(now.Paused) {
		case 0:
			text = "Internet is no longer paused for anybody."
		case 1:
			text = "Internet is paused for one device or network."
		}
		m.Log.Add("info", "schedule", text)
	}
}

// speed runs at most one small test, and only when nothing else shows how fast the line is.
func (m *Manager) speed(ctx context.Context, list []card) {
	now := time.Now()
	m.mu.Lock()
	activeSlow := false
	for _, s := range m.status {
		activeSlow = activeSlow || s.Slow
	}
	var pick *card
	for _, k := range list {
		l := m.links[k.WAN.MAC]
		if k.WAN.MinDown == 0 || !k.ready || !l.internet || now.Before(l.nextSpeed) ||
			l.day == now.YearDay() && l.spent+speedMax > speedDaily {
			continue
		}
		active := slices.ContainsFunc(m.status, func(s Status) bool { return s.Active && s.MAC == k.WAN.MAC })
		due := now.Sub(l.proven) > speedEvery
		switch {
		case l.slow || l.strikes > 0:
		case active && (due || l.worried()):
		case !active && activeSlow && due:
		default:
			continue
		}
		pick = &k
		break
	}
	m.mu.Unlock()
	if pick == nil || !m.testing.TryLock() {
		return
	}
	go func() {
		defer m.testing.Unlock()
		k := *pick
		// Up to five seconds at the minimum speed, but never much of a data plan.
		size := min(int64(k.WAN.MinDown)*1000/8*5, speedMax)
		before := counter(k.Interface.Name, true)()
		kbit, err := m.Settings.measure(ctx, k.Interface.Name, false, size, 4*time.Second, counter(k.Interface.Name, true))
		m.mu.Lock()
		defer m.mu.Unlock()
		l, now := m.links[k.WAN.MAC], time.Now()
		if d := now.YearDay(); d != l.day {
			l.day, l.spent = d, 0
		}
		l.spent += min(size, int64(counter(k.Interface.Name, true)()-before))
		if err != nil { // says nothing about the speed
			l.nextSpeed = now.Add(speedWorried)
			return
		}
		l.down, l.tested = kbit, now
		m.judge(k, l, kbit >= k.WAN.MinDown, now)
	}()
}

// judge needs two results in a row to change its mind.
func (m *Manager) judge(k card, l *link, fast bool, now time.Time) {
	if fast {
		l.proven, l.slowRuns = now, 0
	} else {
		l.slowRuns++
	}
	again := min(speedSlow<<min(max(l.slowRuns-2, 0), 6), 2*time.Hour)
	if fast != l.slow { // agrees with what we believe
		l.strikes = 0
		l.nextSpeed = now.Add(speedWorried)
		if l.slow {
			l.nextSpeed = now.Add(again)
		}
		return
	}
	if l.strikes++; l.strikes < 2 {
		l.nextSpeed = now.Add(speedConfirm)
		return
	}
	l.slow, l.strikes = !fast, 0
	l.nextSpeed = now.Add(speedSlow)
	if l.slow {
		m.Log.Add("warning", "internet", fmt.Sprintf("%s is slow: %.1f Mbit/s, below its minimum of %.1f.", k.label(), float64(l.down)/1000, float64(k.WAN.MinDown)/1000))
	} else {
		m.Log.Add("info", "internet", fmt.Sprintf("%s is fast enough again: %.1f Mbit/s.", k.label(), float64(l.down)/1000))
	}
	m.Kick()
}

func counter(ifname string, rx bool) func() uint64 {
	return func() uint64 { return netstate.Counter(ifname, rx) }
}

var (
	ErrUnknown  = errors.New("There is no such internet connection.")
	ErrObserve  = errors.New("The connection can only be switched after spudrouter took over routing.")
	ErrBusy     = errors.New("A speed test is running. Try again in a moment.")
	ErrNotReady = errors.New("This connection is not connected.")
)

func (m *Manager) find(mac string) (card, config.Config, error) {
	c := m.Engine.Active()
	ifs, err := netstate.List(c)
	if err != nil {
		return card{}, c, err
	}
	for _, k := range cards(c, ifs) {
		if k.WAN.MAC == mac {
			if !k.ready {
				return k, c, ErrNotReady
			}
			return k, c, nil
		}
	}
	return card{}, c, ErrUnknown
}

// Select uses one connection by hand; an empty mac returns to automatic. Unless forced, the
// connection must really reach the internet first.
func (m *Manager) Select(ctx context.Context, mac string, force bool) error {
	if m.Engine.Active().Mode != config.ModeManaged {
		return ErrObserve
	}
	if mac != "" {
		k, _, err := m.find(mac)
		if err != nil {
			return err
		}
		if !force && len(m.Settings.Check) > 0 {
			if err := web(ctx, k.Interface.Name, m.Settings.Check); err != nil {
				return fmt.Errorf("%s does not reach the internet now (%w).", k.label(), err)
			}
		}
	}
	m.mu.Lock()
	m.pinned = mac
	err := events.WriteJSON(m.path, map[string]string{"pinned": mac})
	if l := m.links[mac]; l != nil && mac != "" {
		l.internet, l.why, l.bad, l.webBad, l.portal = true, "", 0, 0, 0
	}
	m.mu.Unlock()
	if err != nil {
		return err
	}
	c := m.Engine.Active()
	ifs, err := netstate.List(c)
	if err != nil {
		return err
	}
	m.decide(c, cards(c, ifs), ifs)
	return nil
}

// Test measures both directions, for up to eight seconds each.
func (m *Manager) Test(ctx context.Context, mac string) error {
	k, _, err := m.find(mac)
	if err != nil {
		return err
	}
	if !m.testing.TryLock() {
		return ErrBusy
	}
	defer m.testing.Unlock()
	const size, limit = 100_000_000, 8 * time.Second
	down, err := m.Settings.measure(ctx, k.Interface.Name, false, size, limit, counter(k.Interface.Name, true))
	if err != nil {
		return fmt.Errorf("The download test failed: %w.", err)
	}
	up, err := m.Settings.measure(ctx, k.Interface.Name, true, size, limit, counter(k.Interface.Name, false))
	if err != nil {
		return fmt.Errorf("The upload test failed: %w.", err)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if l := m.links[mac]; l != nil {
		l.down, l.up, l.tested = down, up, time.Now()
		if k.WAN.MinDown > 0 {
			m.judge(k, l, down >= k.WAN.MinDown, time.Now())
		}
	}
	for i := range m.status {
		if m.status[i].MAC == mac {
			m.status[i].Down, m.status[i].Up, m.status[i].TestedAt = down, up, time.Now().Unix()
		}
	}
	return nil
}
