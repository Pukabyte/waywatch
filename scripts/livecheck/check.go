package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/providers"
	"github.com/TaakoOfficial/waywatch/internal/servers"
)

// checkOpts are the flags of check and scenario.
type checkOpts struct {
	common
	events      time.Duration
	history     bool
	jsonOut     string
	verbose     bool
	deviceID    string
	scenario    scenarioOpts
	runScenario bool
}

func runCheck(args []string, scenario bool) error {
	name := "check"
	if scenario {
		name = "scenario"
	}
	fs := flag.NewFlagSet(name, flag.ExitOnError)
	var o checkOpts
	o.register(fs)
	fs.DurationVar(&o.events, "events", 20*time.Second, "how long to listen to the realtime event stream (0 skips it)")
	fs.BoolVar(&o.history, "history", true, "read the server-side play history (Playback Reporting) when the server has it")
	fs.StringVar(&o.jsonOut, "json", "", "also write the report as JSON to this file")
	fs.BoolVar(&o.verbose, "v", false, "print the data behind each result")
	fs.StringVar(&o.deviceID, "device-id", "waywatch-livecheck", "DeviceId livecheck identifies itself with")
	if scenario {
		o.scenario.register(fs)
	}
	_ = fs.Parse(args)
	o.runScenario = scenario
	if err := o.validate(); err != nil {
		return err
	}
	key, err := o.apiKey()
	if err != nil {
		return err
	}
	ctx, cancel := withTimeout(context.Background(), o.timeout)
	defer cancel()

	rep := &Report{Provider: o.provider, URL: o.url, Started: time.Now().UTC(), out: os.Stdout, verbose: o.verbose, secrets: []string{key}}
	fmt.Printf("livecheck %s: %s at %s\n\n", name, o.provider, o.url)

	p, err := newProvider(o.provider, o.url, key, o.deviceID)
	if err != nil {
		return err
	}
	readChecks(ctx, rep, &o, p)
	if scenario {
		pw, err := secretEnv(o.scenario.passwordEnv, "user password")
		if err != nil {
			return err
		}
		rep.secrets = append(rep.secrets, pw)
		runScenario(ctx, rep, &o, p, pw)
	}
	negativeChecks(ctx, rep, &o)
	rep.summary()
	if o.jsonOut != "" {
		b, _ := json.MarshalIndent(rep, "", "  ")
		if err := os.WriteFile(o.jsonOut, b, 0o600); err != nil {
			return err
		}
	}
	if n := rep.Failed(); n > 0 {
		return fmt.Errorf("%d check(s) failed", n)
	}
	return nil
}

// newProvider builds an adapter exactly as Waywatch does for a stored server:
// same policy-enforcing HTTP client and identification fields.
func newProvider(kind, baseURL, key, deviceID string) (providers.Provider, error) {
	hc, err := servers.HTTPClient(false, "")
	if err != nil {
		return nil, err
	}
	return providers.New(providers.Kind(kind), providers.Config{
		ServerID: 1, BaseURL: baseURL, Credential: providers.Credential{APIKey: key}, HTTP: hc,
		ClientName: "Waywatch", DeviceID: deviceID, Version: "livecheck",
	})
}

// readChecks runs every read-only check the adapter supports.
func readChecks(ctx context.Context, rep *Report, o *checkOpts, p providers.Provider) {
	rep.Run("detect", func() (Status, string, any) {
		hc, _ := servers.HTTPClient(false, "")
		d, err := providers.Detect(ctx, hc, o.url)
		if err != nil {
			return Fail, errText(err), nil
		}
		if string(d.Kind) != o.provider {
			return Fail, fmt.Sprintf("detected %s, expected %s", d.Kind, o.provider), d
		}
		return Pass, fmt.Sprintf("%s %s (%s)", d.Info.Product, d.Info.Version, d.Info.Name), d
	})

	var info providers.ServerInfo
	if rep.Run("info", func() (Status, string, any) {
		var err error
		info, err = p.Info(ctx)
		if err != nil {
			return Fail, errText(err), nil
		}
		if info.ID == "" || info.Version == "" {
			return Fail, "identity without id or version", info
		}
		return Pass, fmt.Sprintf("%s %s on %s", info.Product, info.Version, info.OperatingSystem), info
	}) == Fail {
		return // nothing else can work
	}

	var caps providers.Capabilities
	rep.Run("capabilities", func() (Status, string, any) {
		var err error
		caps, err = p.DetectCapabilities(ctx)
		if err != nil {
			return Fail, errText(err), nil
		}
		eff := providers.Effective(p, caps)
		var parts []string
		for _, c := range providers.AllCapabilities {
			if st, ok := eff[c]; ok {
				parts = append(parts, string(c)+"="+string(st.Support))
			}
		}
		return Pass, strings.Join(parts, " "), eff
	})

	if ul, ok := p.(providers.UserLister); ok {
		rep.Run("users", func() (Status, string, any) {
			users, err := ul.Users(ctx)
			if err != nil {
				return Fail, errText(err), nil
			}
			admins := 0
			for _, u := range users {
				if u.ID == "" || u.Name == "" {
					return Fail, "user without id or name", users
				}
				if u.IsAdmin {
					admins++
				}
			}
			if len(users) == 0 {
				return Fail, "no users returned", nil
			}
			return Pass, fmt.Sprintf("%d users, %d administrators", len(users), admins), users
		})
	}

	if dl, ok := p.(providers.DeviceLister); ok {
		rep.Run("devices", func() (Status, string, any) {
			devs, err := dl.Devices(ctx)
			if err != nil {
				return Fail, errText(err), nil
			}
			for _, d := range devs {
				if d.ID == "" {
					return Fail, "device without id", devs
				}
			}
			names := make([]string, 0, len(devs))
			for _, d := range devs {
				names = append(names, d.Client+"/"+d.Name)
			}
			return Pass, fmt.Sprintf("%d devices: %s", len(devs), strings.Join(names, ", ")), devs
		})
	}

	if ll, ok := p.(providers.LibraryLister); ok {
		rep.Run("libraries", func() (Status, string, any) {
			libs, err := ll.Libraries(ctx)
			if err != nil {
				return Fail, errText(err), nil
			}
			var parts []string
			missing := 0
			for _, l := range libs {
				n := "?"
				if l.ItemCount != nil {
					n = fmt.Sprint(*l.ItemCount)
				} else {
					missing++
				}
				parts = append(parts, fmt.Sprintf("%s (%s, %s items)", l.Name, l.Kind, n))
			}
			if len(libs) == 0 {
				return Fail, "no libraries returned", nil
			}
			if missing > 0 && caps.Has(providers.CapLibraryCounts) {
				return Fail, fmt.Sprintf("%d libraries without a count: %s", missing, strings.Join(parts, "; ")), libs
			}
			return Pass, strings.Join(parts, "; "), libs
		})
	}

	if ll, ok := p.(providers.LibraryLister); ok {
		if il, ok := p.(providers.LibraryItemLister); ok {
			libraryItemsCheck(ctx, rep, ll, il)
		}
	}

	var recent []providers.MediaItem
	if rl, ok := p.(providers.RecentlyAddedLister); ok {
		rep.Run("recently_added", func() (Status, string, any) {
			var err error
			recent, err = rl.RecentlyAdded(ctx, 10)
			if err != nil {
				return Fail, errText(err), nil
			}
			var parts []string
			for _, it := range recent {
				if it.ID == "" || it.Title == "" {
					return Fail, "item without id or title", recent
				}
				parts = append(parts, fmt.Sprintf("%s [%s, %dms]", it.Title, it.Type, it.DurationMS))
			}
			if len(recent) == 0 {
				return Fail, "no items returned (is the library scanned?)", nil
			}
			return Pass, fmt.Sprintf("%d items: %s", len(recent), strings.Join(parts, ", ")), recent
		})
	}

	if imf, ok := p.(providers.ImageFetcher); ok {
		rep.Run("images", func() (Status, string, any) {
			// Items without artwork (for example an episode of a series
			// with no image) answer not found; try the next item.
			tried := 0
			for _, it := range recent {
				if it.ImageItemID == "" {
					continue
				}
				tried++
				body, ct, err := imf.Image(ctx, it.ImageItemID, "primary", 300)
				var pe *providers.Error
				if errors.As(err, &pe) && pe.Kind == providers.ErrNotFound {
					continue
				}
				if err != nil {
					return Fail, errText(err), nil
				}
				n, err := io.Copy(io.Discard, body)
				body.Close()
				if err != nil {
					return Fail, err.Error(), nil
				}
				if n == 0 {
					return Fail, "empty image body", nil
				}
				return Pass, fmt.Sprintf("%s, %d bytes (%s)", ct, n, it.Title), nil
			}
			return Skip, fmt.Sprintf("no recently added item has artwork (%d tried)", tried), nil
		})
	}

	if tl, ok := p.(providers.ScheduledTaskLister); ok {
		rep.Run("scheduled_tasks", func() (Status, string, any) {
			tasks, err := tl.ScheduledTasks(ctx)
			if err != nil {
				return Fail, errText(err), nil
			}
			if len(tasks) == 0 {
				return Fail, "no tasks returned", nil
			}
			states := map[string]int{}
			for _, t := range tasks {
				states[t.State]++
			}
			return Pass, fmt.Sprintf("%d tasks, states %v", len(tasks), states), tasks
		})
	}

	rep.Run("sessions", func() (Status, string, any) {
		ss, err := p.Sessions(ctx)
		if err != nil {
			return Fail, errText(err), nil
		}
		var parts []string
		for _, s := range ss {
			parts = append(parts, describeSession(s))
		}
		if len(ss) == 0 {
			return Pass, "no active sessions", ss
		}
		return Pass, strings.Join(parts, " | "), ss
	})

	if es, ok := p.(providers.EventStreamer); ok && o.events > 0 && !o.runScenario {
		rep.Run("events", func() (Status, string, any) {
			col := startEvents(ctx, es)
			time.Sleep(o.events)
			return col.stopAndJudge(caps)
		})
	}

	if hi, ok := p.(providers.HistoryImporter); ok && o.history && !o.runScenario {
		historyCheck(ctx, rep, caps, hi)
	}
}

// historyCheck reads the server-side history and summarizes it.
func historyCheck(ctx context.Context, rep *Report, caps providers.Capabilities, hi providers.HistoryImporter) []providers.HistoricalPlay {
	var plays []providers.HistoricalPlay
	rep.Run("history_import", func() (Status, string, any) {
		st := caps[providers.CapHistoryImport]
		if !st.Support.Available() {
			return Skip, "server reports history import as " + string(st.Support) + ": " + st.Note, nil
		}
		var rowErrs []string
		err := hi.ImportHistory(ctx, providers.HistoryImportOptions{
			Location: time.Local,
			RowError: func(row string, err error) { rowErrs = append(rowErrs, row+": "+err.Error()) },
		}, func(h providers.HistoricalPlay) error {
			plays = append(plays, h)
			return nil
		})
		if err != nil {
			return Fail, errText(err), nil
		}
		if len(rowErrs) > 0 {
			return Fail, fmt.Sprintf("%d plays read, %d rows rejected: %s", len(plays), len(rowErrs), strings.Join(rowErrs, "; ")), plays
		}
		var parts []string
		for _, h := range plays {
			parts = append(parts, fmt.Sprintf("%s by %q %s watched=%ds", h.Item.Title, h.UserName, h.Method, h.WatchedMS/1000))
		}
		return Pass, fmt.Sprintf("%d plays: %s", len(plays), strings.Join(parts, "; ")), plays
	})
	return plays
}

// negativeChecks verify error classification: a wrong key and a dead port.
func negativeChecks(ctx context.Context, rep *Report, o *checkOpts) {
	rep.Run("bad_credential", func() (Status, string, any) {
		bad, err := newProvider(o.provider, o.url, "livecheck-not-a-valid-key-0000", o.deviceID+"-bad")
		if err != nil {
			return Fail, err.Error(), nil
		}
		_, err = bad.Info(ctx)
		if err == nil {
			return Fail, "Info succeeded with an invalid API key", nil
		}
		if k := providers.KindOf(err); k != providers.ErrUnauthorized {
			return Fail, "expected unauthorized, got " + errText(err), nil
		}
		_, err = bad.Sessions(ctx)
		if providers.KindOf(err) != providers.ErrUnauthorized {
			return Fail, "Sessions with an invalid key: expected unauthorized, got " + fmt.Sprint(err), nil
		}
		return Pass, errText(err), nil
	})
	rep.Run("server_down", func() (Status, string, any) {
		// A loopback port that was just free: nothing listens there.
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return Skip, err.Error(), nil
		}
		addr := l.Addr().String()
		l.Close()
		down, err := newProvider(o.provider, "http://"+addr, "livecheck-key", o.deviceID+"-down")
		if err != nil {
			return Fail, err.Error(), nil
		}
		cctx, cancel := withTimeout(ctx, 20*time.Second)
		defer cancel()
		_, err = down.Info(cctx)
		if providers.KindOf(err) != providers.ErrUnreachable {
			return Fail, "expected unreachable, got " + fmt.Sprint(err), nil
		}
		if es, ok := down.(providers.EventStreamer); ok {
			serr := es.Stream(cctx, func(providers.Event) {})
			if providers.KindOf(serr) != providers.ErrUnreachable {
				return Fail, "event stream: expected unreachable, got " + fmt.Sprint(serr), nil
			}
		}
		return Pass, errText(err), nil
	})
}

func describeSession(s providers.Session) string {
	b := fmt.Sprintf("%s@%s(%s) %q %s %s pos=%ds src=%s/%s/%s %dx%d %s",
		s.UserName, s.DeviceName, s.Client, s.Item.Title, s.State, s.Method, s.PositionMS/1000,
		s.Source.Container, s.Source.VideoCodec, s.Source.AudioCodec, s.Source.Width, s.Source.Height, s.Source.HDR)
	if s.Output != nil {
		b += fmt.Sprintf(" out=%s/%s/%s %dx%d %dbps", s.Output.Container, s.Output.VideoCodec, s.Output.AudioCodec, s.Output.Width, s.Output.Height, s.Output.Bitrate)
	}
	if t := s.Transcode; t != nil {
		b += fmt.Sprintf(" v=%s a=%s reasons=%v hw=%q", t.VideoDecision, t.AudioDecision, t.Reasons, t.HWAccel)
	}
	if s.RemoteAddress != "" {
		b += " from " + s.RemoteAddress
	}
	return b
}

// ---------------------------------------------------------------- events

// eventCollector runs the adapter's event stream in the background.
type eventCollector struct {
	cancel context.CancelFunc
	done   chan error

	mu     sync.Mutex
	counts map[providers.EventKind]int
	seen   map[string]bool // device ids seen in pushed session lists
	first  map[providers.EventKind]time.Time
	start  time.Time
}

func startEvents(parent context.Context, es providers.EventStreamer) *eventCollector {
	ctx, cancel := context.WithCancel(parent)
	c := &eventCollector{cancel: cancel, done: make(chan error, 1), counts: map[providers.EventKind]int{},
		seen: map[string]bool{}, first: map[providers.EventKind]time.Time{}, start: time.Now()}
	go func() {
		c.done <- es.Stream(ctx, func(ev providers.Event) {
			c.mu.Lock()
			defer c.mu.Unlock()
			c.counts[ev.Kind]++
			if _, ok := c.first[ev.Kind]; !ok {
				c.first[ev.Kind] = time.Now()
			}
			for _, s := range ev.Sessions {
				c.seen[s.DeviceID] = true
			}
		})
	}()
	return c
}

// sawDevice reports whether a pushed session list contained deviceID.
func (c *eventCollector) sawDevice(deviceID string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.seen[deviceID]
}

func (c *eventCollector) stop() error {
	c.cancel()
	select {
	case err := <-c.done:
		if errors.Is(err, context.Canceled) {
			return nil
		}
		return err
	case <-time.After(10 * time.Second):
		return errors.New("event stream did not stop within 10s of cancellation")
	}
}

func (c *eventCollector) summary() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	kinds := make([]string, 0, len(c.counts))
	for k, n := range c.counts {
		kinds = append(kinds, fmt.Sprintf("%s=%d (first after %s)", k, n, c.first[k].Sub(c.start).Round(time.Millisecond)))
	}
	sort.Strings(kinds)
	return strings.Join(kinds, ", ")
}

// stopAndJudge stops the stream and decides the result. Realtime events are
// expected only when the server reports the capability.
func (c *eventCollector) stopAndJudge(caps providers.Capabilities) (Status, string, any) {
	err := c.stop()
	sum := c.summary()
	c.mu.Lock()
	connected := c.counts[providers.EventConnected] > 0
	c.mu.Unlock()
	if err != nil {
		if !caps.Has(providers.CapRealtimeEvents) {
			return Skip, "server does not report realtime events: " + errText(err), nil
		}
		return Fail, errText(err) + "; events: " + sum, nil
	}
	if !connected {
		// Emby confirms the subscription only with its first session push,
		// which it sends when something changes; an idle server sends none.
		return Info, "stream stayed open without a connected event (an idle server may push nothing); events: " + sum, nil
	}
	return Pass, sum, nil
}
