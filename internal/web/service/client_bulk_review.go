package service

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/xray"
)

// An omitted field is unchanged. Explicit zero clears a limit.
type BulkReviewPatch struct {
	Total    *int64  `json:"total"`
	Expiry   *int64  `json:"expiry"`
	AddBytes int64   `json:"addBytes"`
	AddDays  int     `json:"addDays"`
	Devices  *int    `json:"devices"`
	Group    *string `json:"group"`
	Renewal  *int    `json:"renewal"`
}
type BulkReviewValues struct {
	Enabled  bool   `json:"enabled"`
	ResetMax int    `json:"resetMax"`
	Total    int64  `json:"total"`
	Expiry   int64  `json:"expiry"`
	Devices  int    `json:"devices"`
	Group    string `json:"group"`
	Interval int    `json:"interval"`
	Day      int    `json:"day"`
	Weekday  int    `json:"weekday"`
}
type BulkReviewRow struct {
	QueuedPlan bool             `json:"queuedPlan,omitempty"`
	Reason     string           `json:"reason,omitempty"`
	Email      string           `json:"email"`
	Before     BulkReviewValues `json:"before"`
	After      BulkReviewValues `json:"after"`
	Status     string           `json:"status"`
}
type BulkReviewResult struct {
	Rows  []BulkReviewRow `json:"rows"`
	Token string          `json:"token"`
	Until int64           `json:"until"`
	*ClientNodeApplyResponse
}

func (p BulkReviewPatch) validate() error {
	const maxBytes = 1<<53 - 1
	if (p.Total != nil && (p.AddBytes != 0 || *p.Total < 0 || *p.Total > maxBytes)) ||
		(p.Expiry != nil && (p.AddDays != 0 || *p.Expiry < 0 || *p.Expiry > 253402300799999)) ||
		p.AddDays > 36500 || p.AddDays < -36500 || p.AddBytes > maxBytes || p.AddBytes < -maxBytes ||
		(p.Devices != nil && (*p.Devices < 0 || *p.Devices > 1000000)) ||
		(p.Group != nil && (len(*p.Group) > 128 || strings.ContainsAny(*p.Group, "\r\n\x00"))) ||
		(p.Renewal != nil && (*p.Renewal < 0 || *p.Renewal > 36500)) ||
		p == (BulkReviewPatch{}) {
		return errors.New("invalid or empty bulk edit")
	}
	return nil
}
func reviewRow(r *model.ClientRecord, p BulkReviewPatch, used, now int64) BulkReviewRow {
	b := BulkReviewValues{r.Enable, r.ResetMax, r.TotalGB, r.ExpiryTime, r.LimitHwid, r.Group, r.Reset, r.ResetDay, r.ResetWeekday}
	row := BulkReviewRow{Email: r.Email, Before: b, After: b, Status: "change"}
	// This endpoint also works on installations without the optional next-plan feature.
	if plans, ok := any(r).(interface{ HasQueuedPlan() bool }); ok && (p.Total != nil || p.Expiry != nil || p.Renewal != nil || p.AddBytes != 0 || p.AddDays != 0) {
		row.QueuedPlan = plans.HasQueuedPlan()
	}
	v := &row.After
	if p.Total != nil {
		v.Total = *p.Total
	} else if p.AddBytes != 0 {
		if b.Total == 0 || b.Total+p.AddBytes <= 0 || b.Total > 1<<53-1-p.AddBytes {
			row.Status = "incompatible"
			return row
		}
		v.Total += p.AddBytes
	}
	if p.Expiry != nil {
		v.Expiry = *p.Expiry
	} else if p.AddDays != 0 {
		delta := int64(p.AddDays) * 86400000
		if b.Expiry < 0 {
			delta = -delta
		}
		const maxDelay = 36500 * 86400000
		const maxDate = 253402300799999
		if b.Expiry == 0 || b.Expiry > maxDate || b.Expiry < -maxDelay || b.Expiry+delta > maxDate || b.Expiry+delta < -maxDelay || (b.Expiry < 0 && b.Expiry+delta >= 0) || (b.Expiry > 0 && b.Expiry+delta <= 0) {
			row.After = b
			row.Status = "incompatible"
			return row
		}
		v.Expiry += delta
	}
	if p.Devices != nil {
		v.Devices = *p.Devices
	}
	if p.Group != nil {
		v.Group = strings.TrimSpace(*p.Group)
	}
	if p.Renewal != nil {
		v.ResetMax = 0
		v.Interval = *p.Renewal
		v.Day = 0
		v.Weekday = 0
	}
	switch {
	case b == *v:
		row.Status = "unchanged"
	case v.Total != b.Total && v.Total > 0 && v.Total <= used:
		row.Status = "overQuota"
	case v.Expiry != b.Expiry && v.Expiry > 0 && v.Expiry <= now:
		row.Status = "expired"
	}
	return row
}

func (s *ClientService) previewReviewRow(r *model.ClientRecord, p BulkReviewPatch, used, now int64) BulkReviewRow {
	row := reviewRow(r, p, used, now)
	if row.Status == "change" && !r.Enable && (row.Before.Total != row.After.Total || row.Before.Expiry != row.After.Expiry) {
		var ct xray.ClientTraffic
		err := database.GetDB().Select("switched_off").Where("email=?", r.Email).Take(&ct).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			row.Status = "failed"
			row.Reason = "usage"
			return row
		}
		row.After.Enabled = err == nil && !ct.SwitchedOff && s.renewalReenables(r.Email, row.After.Total, row.After.Expiry)
	}
	return row
}

var bulkReviewWriter sync.Mutex
var bulkReviewKey = sync.OnceValue(func() []byte {
	key := make([]byte, 32)
	rand.Read(key)
	return key
})

// A remote host can already have used more than the local counter. Check even
// currently unlimited accounts and clients whose old quota is exhausted.
func reviewUsage(db *gorm.DB, emails []string) (map[string]int64, error) {
	used := make(map[string]int64, len(emails))
	for _, batch := range chunkStrings(emails, sqlInChunk) {
		var counters []xray.ClientTraffic
		if err := db.Select("email", "up", "down").Where("email IN ?", batch).Find(&counters).Error; err != nil {
			return nil, err
		}
		rows := make([]xray.ClientTraffic, len(batch))
		ptrs := make([]*xray.ClientTraffic, len(batch))

		byEmail := make(map[string]*xray.ClientTraffic, len(batch))
		for i, email := range batch {
			rows[i] = xray.ClientTraffic{Email: email, Total: 1<<53 - 1}
			ptrs[i] = &rows[i]
			byEmail[email] = ptrs[i]
		}
		for _, r := range counters {
			if row := byEmail[r.Email]; row != nil {
				row.Up, row.Down = r.Up, r.Down
			}
		}
		if err := applyFreshGlobalTraffic(db, ptrs, globalTrafficFreshSince(db.NowFunc())); err != nil {
			return nil, err
		}
		if err := overlayNodeUsage(db, rows); err != nil {
			return nil, err
		}
		for _, r := range rows {
			used[r.Email] = clampedTrafficAdd(r.Up, r.Down)
		}
	}
	return used, nil
}

// Recompute the entire review on apply, including the group membership and
// safety checks. Ordinary usage changes only stale the preview if a cap is crossed.
func (s *ClientService) ReviewBulkEdit(ib *InboundService, emails []string, scope *GroupBulkScope, patch BulkReviewPatch, token string, until int64) (BulkReviewResult, bool, error) {
	var out BulkReviewResult
	if err := patch.validate(); err != nil {
		return out, false, err
	}
	if scope != nil {
		emails = scope.emails
	}
	emails = trimmedUniqueEmails(emails)
	if len(emails) == 0 || len(emails) > 2000 {
		return out, false, errors.New("select 1–2000 clients")
	}
	slices.Sort(emails)
	if token != "" {
		bulkReviewWriter.Lock()
		defer bulkReviewWriter.Unlock()
	}
	end, ok := BeginDatabaseWork()
	if !ok {
		return out, false, ErrDatabaseRestoring
	}
	defer end()
	generation := database.ConnectionGeneration()
	if scope != nil && scope.deleteGeneration != generation {
		return out, false, errGroupSelectionStale
	}
	db := database.GetDB()
	if patch.Group != nil {
		name := strings.TrimSpace(*patch.Group)
		if name != "" {
			var group model.ClientGroup
			if err := db.Where("LOWER(name) = LOWER(?)", name).Order("id").First(&group).Error; err == nil {
				name = group.Name
			} else if !errors.Is(err, gorm.ErrRecordNotFound) {
				return out, false, err
			}
		}
		patch.Group = &name
	}
	records, err := scope.records(db, emails, false)
	if err != nil {
		return out, false, err
	}
	used, err := reviewUsage(db, emails)
	if err != nil {
		return out, false, err
	}
	now := time.Now().UnixMilli()
	if token == "" {
		until = now + 300000
	}
	out.Until = until
	h := hmac.New(sha256.New, bulkReviewKey())
	enc := json.NewEncoder(h)
	_ = enc.Encode(generation)
	if scope != nil {
		_ = enc.Encode(scope.group)
	}
	_ = enc.Encode(patch)
	_ = enc.Encode(until)
	for _, email := range emails {
		r := records[email]
		if r == nil {
			return out, false, errors.New("selection changed, refresh clients")
		}
		_ = enc.Encode([]any{r.Id, r.SnapshotRevision, r.UpdatedAt})
		row := s.previewReviewRow(r, patch, used[email], now)
		_ = enc.Encode(row)
		out.Rows = append(out.Rows, row)
	}
	out.Token = fmt.Sprintf("%x", h.Sum(nil))
	if token == "" {
		return out, false, nil
	}
	if until < now || until > now+300000 || !hmac.Equal([]byte(token), []byte(out.Token)) {
		return BulkReviewResult{}, false, errors.New("preview expired or selection changed, preview again")
	}
	// Use the normal per-client update path for protocol validation, node
	// propagation, history, and client identity. Report partial outcomes.
	restart := false
	for i, row := range out.Rows {
		if row.Status != "change" {
			continue
		}
		r := records[row.Email]
		fresh, err := s.GetByID(r.Id)
		if err != nil || fresh.SnapshotRevision != r.SnapshotRevision || fresh.UpdatedAt != r.UpdatedAt || fresh.Email != row.Email || fresh.Group != r.Group {
			out.Rows[i].Status = "stale"
			continue
		}
		if row.After.Total > 0 && row.Before.Total != row.After.Total {
			current, err := reviewUsage(db, []string{row.Email})
			if err != nil {
				out.Rows[i].Status = "failed"
				out.Rows[i].Reason = "usage"
				continue
			}
			if current[row.Email] >= row.After.Total {
				out.Rows[i].Status = "overQuota"
				continue
			}
		}
		if s.previewReviewRow(fresh, patch, 0, db.NowFunc().UnixMilli()) != row {
			out.Rows[i].Status = "stale"
			continue
		}
		client := fresh.ToClient()
		v := row.After
		client.TotalGB, client.ExpiryTime, client.Group = v.Total, v.Expiry, v.Group
		client.Reset, client.ResetDay, client.ResetWeekday, client.ResetMax = v.Interval, v.Day, v.Weekday, v.ResetMax
		writer := *s
		writer.reviewGuard = &bulkReviewGuard{expected: r, enable: v.Enabled}
		nr, err := writer.update(ib, r.Id, *client, v.Devices, true, nil)
		restart = restart || nr
		if errors.Is(err, errStaleBulkReview) {
			out.Rows[i].Status = "stale"
		} else if err != nil {
			out.Rows[i].Reason = "update"
			out.Rows[i].Status = "failed"
		} else {
			out.Rows[i].Status = "applied"
		}
	}
	out.ClientNodeApplyResponse = s.NodeApplyResponse()
	return out, restart, nil
}

type bulkReviewGuard struct {
	expected *model.ClientRecord
	enable   bool
}

var errStaleBulkReview = errors.New("client changed after review")

func (g *bulkReviewGuard) check(tx *gorm.DB) error {
	if g == nil {
		return nil
	}
	var count int64
	r := g.expected
	if err := tx.Model(&model.ClientRecord{}).Where("id=? AND email=? AND snapshot_revision=? AND updated_at=?", r.Id, r.Email, r.SnapshotRevision, r.UpdatedAt).Count(&count).Error; err != nil {
		return err
	}
	if count != 1 {
		return errStaleBulkReview
	}
	return nil
}
