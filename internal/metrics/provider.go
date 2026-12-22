package metrics

import (
	"math"
	"sync"

	"github.com/TaakoOfficial/waywatch/internal/providers"
)

// Provider metrics deliberately cover only calls made through httpx.Client
// and adapter-level local reader operations. They do not claim to count direct
// HTTP, websocket frames, or individual SQL statements.
var providerDurationBuckets = []float64{.005, .01, .025, .05, .1, .25, .5, 1, 2.5, 5, 10, 30, 60}

var providerOperations = map[string]struct{}{
	"system": {}, "sessions": {}, "playback_control": {}, "history": {}, "images": {}, "tasks": {},
	"devices": {}, "users": {}, "libraries": {}, "library_items": {}, "recently_added": {}, "item_detail": {}, "other": {},
}

type providerKey struct {
	operation string
	source    providers.OperationSource
	outcome   string
}

type providerValue struct {
	count   uint64
	sum     float64
	buckets []uint64
}

type providerSlot struct {
	mu       sync.Mutex
	active   bool
	provider providers.Kind
	values   map[providerKey]*providerValue
}

// ProviderRecorder is a bounded in-memory recorder. A slot is allocated only
// for a configured server that builds a provider, and removed on server delete.
// Operations, source and outcome are finite vocabularies, so each live server
// has a fixed maximum number of series.
type ProviderRecorder struct {
	mu    sync.Mutex
	slots map[int64]*providerSlot
}

func newProviderRecorder() *ProviderRecorder {
	return &ProviderRecorder{slots: map[int64]*providerSlot{}}
}

func (r *ProviderRecorder) ForServer(serverID int64, kind providers.Kind) providers.Observer {
	if r == nil || serverID <= 0 || !kind.Valid() {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if slot := r.slots[serverID]; slot != nil {
		slot.mu.Lock()
		if slot.provider != kind {
			slot.active = false
			slot.values = nil
			slot.mu.Unlock()
			slot = &providerSlot{active: true, provider: kind, values: map[providerKey]*providerValue{}}
			r.slots[serverID] = slot
			return providerObserver{slot: slot}
		}
		slot.active = true
		slot.mu.Unlock()
		return providerObserver{slot: slot}
	}
	slot := &providerSlot{active: true, provider: kind, values: map[providerKey]*providerValue{}}
	r.slots[serverID] = slot
	return providerObserver{slot: slot}
}

func (r *ProviderRecorder) RemoveServer(serverID int64) {
	if r == nil {
		return
	}
	r.mu.Lock()
	slot := r.slots[serverID]
	delete(r.slots, serverID)
	r.mu.Unlock()
	if slot != nil {
		slot.mu.Lock()
		slot.active = false
		slot.values = nil
		slot.mu.Unlock()
	}
}

type providerObserver struct{ slot *providerSlot }

func (o providerObserver) Observe(v providers.OperationObservation) {
	if o.slot == nil {
		return
	}
	op := v.Operation
	if _, ok := providerOperations[op]; !ok {
		op = "other"
	}
	source := v.Source
	if source != providers.OperationSourceAPI && source != providers.OperationSourceLocalDB {
		return
	}
	outcome := "error"
	if v.Success {
		outcome = "success"
	}
	d := v.Duration.Seconds()
	if d < 0 || math.IsNaN(d) || math.IsInf(d, 0) {
		d = 0
	}
	o.slot.mu.Lock()
	defer o.slot.mu.Unlock()
	if !o.slot.active {
		return
	}
	k := providerKey{operation: op, source: source, outcome: outcome}
	value := o.slot.values[k]
	if value == nil {
		value = &providerValue{buckets: make([]uint64, len(providerDurationBuckets))}
		o.slot.values[k] = value
	}
	value.count++
	value.sum += d
	for i, bound := range providerDurationBuckets {
		if d <= bound {
			value.buckets[i]++
		}
	}
}

type providerSample struct {
	serverID int64
	provider providers.Kind
	key      providerKey
	count    uint64
	sum      float64
	buckets  []uint64
}

func (r *ProviderRecorder) snapshot() []providerSample {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	slots := make([]struct {
		id   int64
		slot *providerSlot
	}, 0, len(r.slots))
	for id, slot := range r.slots {
		slots = append(slots, struct {
			id   int64
			slot *providerSlot
		}{id, slot})
	}
	r.mu.Unlock()
	var out []providerSample
	for _, entry := range slots {
		entry.slot.mu.Lock()
		if entry.slot.active {
			for key, value := range entry.slot.values {
				out = append(out, providerSample{serverID: entry.id, provider: entry.slot.provider, key: key, count: value.count, sum: value.sum, buckets: append([]uint64(nil), value.buckets...)})
			}
		}
		entry.slot.mu.Unlock()
	}
	return out
}
