package sub

import (
	"crypto/sha256"
	"errors"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

// Each opt-in records at most one day of successful body GETs, in memory
// only. The observer never stores request URLs, headers, IPs or device IDs.
const (
	historyMaxSubscriptions = 128
	historyMaxRows          = 20
	historyLifetime         = 24 * time.Hour
)

var ErrDiagnosticCapacity = errors.New("subscription history is at capacity, turn off another recording first")

type Refresh struct {
	At      int64  `json:"at"`
	App     string `json:"app"`
	Version string `json:"version"`
	Format  string `json:"format"`
}

type History struct {
	Until int64     `json:"until"`
	Rows  []Refresh `json:"rows"`
	timer *time.Timer
	since time.Time
}

type diagnosticHistory struct {
	mu         sync.Mutex
	generation uint64
	entries    map[[sha256.Size]byte]*History
}

// Only retain a known application label and short numeric release. A client
// can send arbitrary strings in its User-Agent, including credentials.
var appPattern = regexp.MustCompile(`(?i)^(v2rayNG|v2rayN|Streisand|HiddifyNext|Hiddify|NekoBox|Happ|Shadowrocket|Loon|Incy|Mihomo|Clash[- ]?Verge|Clash(?:Meta)?|FlClash|sing-box|curl|Wget|v2box|v2rayTun)(?:[/ ]v?([0-9]{1,4}(?:\.[0-9]{1,4}){0,3}))?(?:$|[ /(;_-])`)

func parseRefresh(ua, format string, now time.Time) Refresh {
	r := Refresh{At: now.UnixMilli(), App: "Other", Format: format}
	if match := appPattern.FindStringSubmatch(ua); match != nil {
		r.App = strings.Clone(match[1])
		r.Version = strings.Clone(match[2])
	}
	return r
}

func (h *diagnosticHistory) clearLocked() {
	for _, v := range h.entries {
		v.timer.Stop()
	}
	h.entries = nil
}

func (h *diagnosticHistory) close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.clearLocked()
}

func (h *diagnosticHistory) access(subID, action string, generation uint64, now time.Time) (History, error) {
	key := subscriptionFetchKey(subID)
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.generation != generation {
		h.clearLocked()
		h.generation = generation
	}
	for k, v := range h.entries {
		if now.UnixMilli() >= v.Until {
			v.timer.Stop()
			delete(h.entries, k)
		}
	}
	entry := h.entries[key]
	switch action {
	case "enable":
		if entry == nil {
			if len(h.entries) >= historyMaxSubscriptions {
				return History{}, ErrDiagnosticCapacity
			}
			if h.entries == nil {
				h.entries = make(map[[sha256.Size]byte]*History)
			}
			entry = &History{since: now, Until: now.Add(historyLifetime).UnixMilli()}
			h.entries[key] = entry
			// Expire unused subscriptions even if no more requests arrive.
			entry.timer = time.AfterFunc(historyLifetime, func() {
				h.mu.Lock()
				defer h.mu.Unlock()
				if h.entries[key] == entry {
					delete(h.entries, key)
				}
			})
		}
	case "disable":
		if entry != nil {
			entry.timer.Stop()
		}
		delete(h.entries, key)
		return History{}, nil
	case "clear":
		if entry != nil {
			entry.Rows = nil
			entry.since = now
		}
	}
	if entry == nil {
		return History{}, nil
	}
	return History{Until: entry.Until, Rows: slices.Clone(entry.Rows)}, nil
}

func (h *diagnosticHistory) record(observation *subscriptionFetchObservation, ua string, now time.Time) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if observation.generation != h.generation {
		return
	}
	entry := h.entries[observation.key]
	if entry == nil || observation.started.Before(entry.since) {
		return
	}
	if now.UnixMilli() >= entry.Until {
		entry.timer.Stop()
		delete(h.entries, observation.key)
		return
	}
	if len(entry.Rows) == historyMaxRows {
		copy(entry.Rows, entry.Rows[1:])
		entry.Rows = entry.Rows[:historyMaxRows-1]
	}
	entry.Rows = append(entry.Rows, parseRefresh(ua, observation.format, now))
}
