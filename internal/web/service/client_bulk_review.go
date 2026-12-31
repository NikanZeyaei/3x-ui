package service

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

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
	Total    int64  `json:"total"`
	Expiry   int64  `json:"expiry"`
	Devices  int    `json:"devices"`
	Group    string `json:"group"`
	Interval int    `json:"interval"`
	Day      int    `json:"day"`
	Weekday  int    `json:"weekday"`
}
type BulkReviewRow struct {
	Email  string           `json:"email"`
	Before BulkReviewValues `json:"before"`
	After  BulkReviewValues `json:"after"`
	Status string           `json:"status"`
}
type BulkReviewResult struct {
	Rows  []BulkReviewRow `json:"rows"`
	Token string          `json:"token"`
	Until int64           `json:"until"`
	*ClientNodeApplyResponse
}

func (p BulkReviewPatch) validate() error {
	const maxBytes = 1<<53 - 1
	if (p.Total != nil && (p.AddBytes != 0 || *p.Total < 0 || *p.Total > maxBytes)) || (p.Expiry != nil && (p.AddDays != 0 || *p.Expiry < 0 || *p.Expiry > 253402300799999)) || p.AddDays > 36500 || p.AddDays < -36500 || p.AddBytes > maxBytes || p.AddBytes < -maxBytes || (p.Devices != nil && (*p.Devices < 0 || *p.Devices > 1000000)) || (p.Group != nil && (len(*p.Group) > 128 || strings.ContainsAny(*p.Group, "\r\n\x00"))) || (p.Renewal != nil && (*p.Renewal < 0 || *p.Renewal > 36500)) || p == (BulkReviewPatch{}) {
		return errors.New("invalid or empty bulk edit")
	}
	return nil
}
func reviewRow(r *model.ClientRecord, p BulkReviewPatch, used, now int64) BulkReviewRow {
	b := BulkReviewValues{r.TotalGB, r.ExpiryTime, r.LimitHwid, r.Group, r.Reset, r.ResetDay, r.ResetWeekday}
	row := BulkReviewRow{r.Email, b, b, "change"}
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
		v.Expiry += delta
		if b.Expiry == 0 || (b.Expiry < 0 && v.Expiry >= 0) || (b.Expiry > 0 && v.Expiry <= 0) {
			row.Status = "incompatible"
			return row
		}
	}
	if p.Devices != nil {
		v.Devices = *p.Devices
	}
	if p.Group != nil {
		v.Group = strings.TrimSpace(*p.Group)
	}
	if p.Renewal != nil {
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

var bulkReviewWriter sync.Mutex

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
	db := database.GetDB()
	records, err := scope.records(db, emails, false)
	if err != nil {
		return out, false, err
	}
	used := map[string]int64{}
	for _, batch := range chunkStrings(emails, sqlInChunk) {
		var rows []xray.ClientTraffic
		if err := db.Select("email", "up", "down").Where("email IN ?", batch).Find(&rows).Error; err != nil {
			return out, false, err
		}
		for _, r := range rows {
			used[r.Email] = r.Up + r.Down
		}
	}
	now := time.Now().UnixMilli()
	if token == "" {
		until = now + 300000
	}
	out.Until = until
	h := sha256.New()
	enc := json.NewEncoder(h)
	_ = enc.Encode(patch)
	_ = enc.Encode(until)
	for _, email := range emails {
		r := records[email]
		if r == nil {
			return out, false, errors.New("selection changed, refresh clients")
		}
		_ = enc.Encode([]any{r.Id, r.SnapshotRevision, r.UpdatedAt})
		row := reviewRow(r, patch, used[email], now)
		_ = enc.Encode(row)
		out.Rows = append(out.Rows, row)
	}
	out.Token = fmt.Sprintf("%x", h.Sum(nil))
	if token == "" {
		return out, false, nil
	}
	if until < now || until > now+300000 || token != out.Token {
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
		client := fresh.ToClient()
		v := row.After
		client.TotalGB, client.ExpiryTime, client.Group = v.Total, v.Expiry, v.Group
		client.Reset, client.ResetDay, client.ResetWeekday = v.Interval, v.Day, v.Weekday
		nr, err := s.update(ib, r.Id, *client, v.Devices, true, nil)
		restart = restart || nr
		if err != nil {
			out.Rows[i].Status = "failed"
		} else {
			out.Rows[i].Status = "applied"
		}
	}
	out.ClientNodeApplyResponse = s.NodeApplyResponse()
	return out, restart, nil
}
