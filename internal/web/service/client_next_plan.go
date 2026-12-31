package service

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/logger"
	"github.com/mhsanaei/3x-ui/v3/internal/xray"
)

// The next allowance is an immutable snapshot, independent of the existing
// renewal schedule. Byte limits use the same unit as client_traffics.total.
type NextPlanTerms struct {
	Bytes    int64 `json:"bytes"`
	Days     int   `json:"days"`
	Carry    bool  `json:"carry"`
	FirstUse bool  `json:"firstUse"`
}

type NextPlan struct {
	NextPlanTerms
	ID string `json:"id"`
}

type NextPlanRequest struct {
	Email      string `json:"email"`
	ClientID   int    `json:"clientId"`
	Action     string `json:"action"`
	ExpectedID string `json:"expectedId"`
	NextPlanTerms
}

type NextPlanState struct {
	ClientID  int       `json:"clientId"`
	Plan      *NextPlan `json:"plan"`
	Enabled   bool      `json:"enabled"`
	Used      int64     `json:"used"`
	Total     int64     `json:"total"`
	Expiry    int64     `json:"expiry"`
	Recurring bool      `json:"recurring"`
}

func (p NextPlanTerms) valid() bool {
	return p.Days > 0 && p.Days <= 36500 && p.Bytes > 0 && p.Bytes <= 1<<53-1
}

func (p *NextPlan) description() string {
	if p == nil {
		return ""
	}
	label := fmt.Sprintf("%g GB, %d days", float64(p.Bytes)/(1<<30), p.Days)
	if p.Carry {
		label += ", carry over"
	}
	if p.FirstUse {
		label += ", first use"
	}
	return label
}

func decodeNextPlan(raw *string) (*NextPlan, error) {
	if raw == nil {
		return nil, nil
	}
	var p NextPlan
	if json.Unmarshal([]byte(*raw), &p) != nil || !p.valid() || p.ID == "" {
		return nil, errors.New("invalid stored next plan")
	}
	return &p, nil
}

// Use the stored value as a revision so recovery cannot clear a replacement.
func readablePlan(raw *string) *NextPlan {
	p, err := decodeNextPlan(raw)
	if err != nil {
		return &NextPlan{ID: fmt.Sprintf("invalid-%x", sha256.Sum256([]byte(*raw)))}
	}
	return p
}

func (s *ClientService) NextPlan(email string) (*NextPlanState, error) {
	db := database.GetDB()
	var client model.ClientRecord
	if err := db.Select("id, next_plan, enable, total_gb, expiry_time").Where("email = ?", email).Take(&client).Error; err != nil {
		return nil, err
	}
	plan := readablePlan(client.NextPlan)
	var rows []xray.ClientTraffic
	if err := db.Where("email = ?", email).Find(&rows).Error; err != nil {
		return nil, err
	}
	var attachments int64
	if err := db.Model(&model.ClientInbound{}).Where("client_id = ?", client.Id).Count(&attachments).Error; err != nil {
		return nil, err
	}
	if len(rows) == 0 || attachments == 0 {
		if plan == nil {
			return nil, errors.New("attach the client to an inbound before scheduling a plan")
		}
		// Keep an existing purchase visible and cancellable while detached.
		return &NextPlanState{ClientID: client.Id, Plan: plan, Total: client.TotalGB, Expiry: client.ExpiryTime}, nil
	}
	if _, err := depletedByAnyServer(db, rows); err != nil {
		return nil, err
	}
	row := rows[0]
	eligible := client.Enable && row.Enable
	if !row.Enable && !client.Enable && !row.SwitchedOff {
		restored, err := lifecycleDisabledEmails(db, rows)
		if err != nil {
			return nil, err
		}
		_, eligible = restored[email]
	}
	return &NextPlanState{ClientID: client.Id, Plan: plan, Enabled: eligible && !row.SwitchedOff,
		Used: clampedTrafficAdd(row.Up, row.Down), Total: row.Total, Expiry: row.ExpiryTime,
		Recurring: row.Reset > 0 || row.ResetWeekday > 0 || row.ResetDay > 0}, nil
}

func (s *InboundService) ChangeNextPlan(input NextPlanRequest) error {
	return s.ChangeNextPlanWithStatus(input, nil)
}

func (s *InboundService) ChangeNextPlanWithStatus(input NextPlanRequest, status *ClientNodeApplyResponse) error {
	if input.Email == "" || input.ClientID <= 0 {
		return errors.New("client identity required")
	}
	batch := newTrafficMutationBatch()
	err := runSerializedTx(func(tx *gorm.DB) error {
		var client model.ClientRecord
		if err := tx.Select("id,next_plan").Where("id = ? AND email = ?", input.ClientID, input.Email).Take(&client).Error; err != nil {
			return err
		}
		old := readablePlan(client.NextPlan)
		if old != nil && !old.valid() && input.Action != "cancel" {
			return errors.New("remove the invalid plan first")
		}
		if (old == nil && input.ExpectedID != "") || (old != nil && old.ID != input.ExpectedID) {
			return errors.New("next plan changed, reopen it and try again")
		}
		var replacement *NextPlan
		var value *string
		switch input.Action {
		case "queue":
			if !input.valid() {
				return errors.New("a positive traffic allowance and 1 to 36500 days are required")
			}
			var count int64
			if err := tx.Model(&model.ClientInbound{}).Where("client_id = ? AND EXISTS (SELECT 1 FROM client_traffics WHERE email = ?)", client.Id, input.Email).Count(&count).Error; err != nil {
				return err
			}
			if count == 0 {
				return errors.New("attach a client to an inbound first")
			}
			replacement = &NextPlan{NextPlanTerms: input.NextPlanTerms, ID: uuid.NewString()}
			b, err := json.Marshal(replacement)
			if err != nil {
				return err
			}
			encoded := string(b)
			value = &encoded
		case "cancel", "activate":
			if old == nil {
				return errors.New("no plan is queued")
			}
			if input.Action == "activate" {
				if err := activateNextPlansTx(tx, batch, input.Email); err != nil {
					return err
				}
				return batch.markNodesTx(tx)
			}
		default:
			return errors.New("unknown next plan action")
		}
		if err := tx.Table("clients").Where("id = ?", client.Id).UpdateColumn("next_plan", value).Error; err != nil {
			return err
		}
		return logClientChangesTx(tx, []model.ClientChangeLog{{Email: input.Email, Field: "Next plan", OldValue: old.description(), NewValue: replacement.description(), Source: clientChangeSourcePanel}})
	})
	if err == nil && len(batch.renewedEmails) > 0 {
		if status != nil {
			status.NodePending = len(batch.nodeIDs) > 0
		}
		if s.applyTrafficMutationBatch(batch) {
			(&XrayService{}).SetToNeedRestart()
		}
		s.resetMtprotoClientQuotas(batch.renewedEmails)
		InvalidateSubData()
	}
	return err
}

// A single writer transaction changes all bindings, closes the old usage
// window, resets the accounting epoch and consumes the pending purchase.
// The absence of a pending plan makes subsequent ticks and retries harmless.
// forceEmail bypasses only the time/usage test, never an operator disable.
func activateNextPlansTx(tx *gorm.DB, batch *trafficMutationBatch, forceEmail string) error {
	query := tx.Table("clients c").Select("c.email, c.next_plan, c.enable").
		Where("c.next_plan IS NOT NULL").
		Where("EXISTS (SELECT 1 FROM client_inbounds ci WHERE ci.client_id = c.id)")
	if forceEmail != "" {
		query = query.Where("c.email = ?", forceEmail)
	}
	type candidate struct {
		Enable   bool
		Email    string
		NextPlan *string
	}
	var candidates []candidate
	if err := query.Scan(&candidates).Error; err != nil {
		return err
	}
	if len(candidates) == 0 && forceEmail == "" {
		return nil
	}
	candidates, err := withoutClientsOfMoves(tx, candidates, func(c candidate) string { return c.Email })
	if err != nil {
		return err
	}
	emails := make([]string, 0, len(candidates))
	plans := make(map[string]*NextPlan, len(candidates))
	enabled := make(map[string]bool, len(candidates))
	for _, c := range candidates {
		p, err := decodeNextPlan(c.NextPlan)
		if err != nil {
			if forceEmail != "" {
				return err
			}
			logger.Warning("Skipping corrupt next plan:", err)
			continue
		}
		plans[c.Email] = p
		enabled[c.Email] = c.Enable
		emails = append(emails, c.Email)
	}
	var due []xray.ClientTraffic
	now := tx.NowFunc().UnixMilli()
	for _, chunk := range chunkStrings(emails, sqlInChunk) {
		var rows []xray.ClientTraffic
		if err := tx.Where("email IN ? AND switched_off = ?", chunk, false).Find(&rows).Error; err != nil {
			return err
		}
		if _, err := depletedByAnyServer(tx, rows); err != nil {
			return err
		}
		var paused []xray.ClientTraffic
		for _, r := range rows {
			if !r.Enable && !enabled[r.Email] {
				paused = append(paused, r)
			}
		}
		restored, err := lifecycleDisabledEmails(tx, paused)
		if err != nil {
			return err
		}
		for _, row := range rows {
			if _, ok := restored[row.Email]; !ok && (!row.Enable || !enabled[row.Email]) {
				continue
			}
			if forceEmail != "" || row.ExpiryTime > 0 && row.ExpiryTime <= now || row.Total > 0 && clampedTrafficAdd(row.Up, row.Down) >= row.Total {
				due = append(due, row)
			}
		}
	}
	if len(due) == 0 {
		if forceEmail != "" {
			return errors.New("enable the client and finish any inbound moves before activating")
		}
		return nil
	}
	if forceEmail != "" {
		return applyNextPlansTx(tx, batch, due, plans, now, clientChangeSourcePanel)
	}
	// A stale binding on one client must not roll back normal renewals and
	// cutoffs for every other client. The common path is one batched write.
	// Isolate a rejected batch into smaller groups only when necessary.
	var apply func([]xray.ClientTraffic) error
	apply = func(rows []xray.ClientTraffic) error {
		pending := newTrafficMutationBatch()
		rejected, fatal := withMergeSavepoint(tx, func() error {
			return applyNextPlansTx(tx, pending, rows, plans, now, clientChangeSourceRenew)
		})
		if fatal != nil {
			return fatal
		}
		if rejected == nil {
			for id := range pending.nodeIDs {
				batch.addNode(id)
			}
			batch.localPlans = append(batch.localPlans, pending.localPlans...)
			batch.renewedEmails = append(batch.renewedEmails, pending.renewedEmails...)
			return nil
		}
		if len(rows) == 1 {
			logger.Warning("Next plan activation rolled back:", rejected)
			return nil
		}
		middle := len(rows) / 2
		if err := apply(rows[:middle]); err != nil {
			return err
		}
		return apply(rows[middle:])
	}
	return apply(due)
}

func applyNextPlansTx(tx *gorm.DB, batch *trafficMutationBatch, due []xray.ClientTraffic, plans map[string]*NextPlan, now int64, source string) error {
	updates := make(map[string]xray.ClientTraffic, len(due))
	var changes []model.ClientChangeLog
	emails := make([]string, 0, len(due))
	for _, r := range due {
		p := plans[r.Email]
		quota := p.Bytes
		if p.Carry && r.Total > 0 {
			quota = clampedTrafficAdd(quota, max(int64(0), r.Total-clampedTrafficAdd(r.Up, r.Down)))
		}
		duration := int64(p.Days) * int64(24*time.Hour/time.Millisecond)
		expiry := now + duration
		if p.FirstUse {
			expiry = -duration
		}
		changes = append(changes,
			model.ClientChangeLog{Email: r.Email, Source: source, Field: "Next plan", OldValue: p.description(), NewValue: "Activated"},
			model.ClientChangeLog{Email: r.Email, Source: source, Field: "dataLimit", OldValue: fmt.Sprint(r.Total), NewValue: fmt.Sprint(quota)},
			model.ClientChangeLog{Email: r.Email, Source: source, Field: "expiry", OldValue: fmt.Sprint(r.ExpiryTime), NewValue: fmt.Sprint(expiry)})
		r.Total = quota
		r.ExpiryTime = expiry
		updates[r.Email] = r
		emails = append(emails, r.Email)
	}
	if err := writeNextPlanBindings(tx, batch, emails, updates, now); err != nil {
		return err
	}
	if err := recordRenewedPeriodsTx(tx, emails, changes); err != nil {
		return err
	}
	for _, email := range emails {
		r := updates[email]
		if err := tx.Table("clients").Where("email = ?", email).Updates(map[string]any{
			"enable": true, "next_plan": nil, "expiry_time": r.ExpiryTime, "total_gb": r.Total, "updated_at": now,
			"reset": 0, "reset_day": 0, "reset_weekday": 0, "reset_max": 0,
		}).Error; err != nil {
			return err
		}
		if err := tx.Model(&xray.ClientTraffic{}).Where("email = ?", email).Updates(map[string]any{
			"expiry_time": r.ExpiryTime, "total": r.Total, "enable": true, "up": 0, "down": 0, "counter_epoch": gorm.Expr("counter_epoch + 1"),
			"reset": 0, "reset_day": 0, "reset_weekday": 0, "reset_max": 0, "reset_count": 0,
		}).Error; err != nil {
			return err
		}
	}
	if err := clearGlobalTraffic(tx, emails...); err != nil {
		return err
	}
	// Nodes did not receive the queued terms. Use explicit durable reset
	// commands instead of waiting for the old renewal schedule to run.
	if _, err := queueNodeResets(tx, emails, ResetByHand); err != nil {
		return err
	}
	batch.renewedEmails = append(batch.renewedEmails, emails...)
	return nil
}

func writeNextPlanBindings(tx *gorm.DB, batch *trafficMutationBatch, emails []string, updates map[string]xray.ClientTraffic, now int64) error {
	byInbound := map[int][]string{}
	var ids []int
	for _, chunk := range chunkStrings(emails, sqlInChunk) {
		var links []struct {
			InboundID int
			Email     string
		}
		if err := tx.Table("client_inbounds ci").Select("ci.inbound_id, c.email").Joins("JOIN clients c ON c.id = ci.client_id").Where("c.email IN ?", chunk).Scan(&links).Error; err != nil {
			return err
		}
		for _, link := range links {
			if _, exists := byInbound[link.InboundID]; !exists {
				ids = append(ids, link.InboundID)
			}
			byInbound[link.InboundID] = append(byInbound[link.InboundID], link.Email)
		}
	}
	var writes []inboundSettingsUpdate
	for _, chunk := range chunkInts(ids, sqlInChunk) {
		var inbounds []model.Inbound
		if err := tx.Where("id IN ?", chunk).Find(&inbounds).Error; err != nil {
			return err
		}
		if len(inbounds) != len(chunk) {
			return errors.New("inbound disappeared during plan activation")
		}
		for _, ib := range inbounds {
			members := byInbound[ib.Id]
			restore := map[string]struct{}{}
			patch, err := patchSettingsClientsByEmail(ib.Id, ib.Settings, members, func(email string, fields map[string]json.RawMessage) (bool, error) {
				r := updates[email]
				if !r.Enable {
					restore[email] = struct{}{}
					fields["enable"] = json.RawMessage("true")
				}
				fields["totalGB"] = json.RawMessage(strconv.FormatInt(r.Total, 10))
				fields["expiryTime"] = json.RawMessage(strconv.FormatInt(r.ExpiryTime, 10))
				fields["updated_at"] = json.RawMessage(strconv.FormatInt(now, 10))
				for _, key := range []string{"reset", "resetDay", "resetWeekday", "resetMax"} {
					fields[key] = json.RawMessage("0")
				}
				return true, nil
			})
			if err != nil {
				return err
			}
			if patch.matched != len(members) {
				return fmt.Errorf("inbound %d client list changed during plan activation", ib.Id)
			}
			writes = append(writes, inboundSettingsUpdate{inboundId: ib.Id, newSettings: patch.settings})
			if ib.NodeID != nil {
				batch.addNode(*ib.NodeID)
			} else if len(restore) > 0 && ib.Enable {
				ib.Settings = patch.settings
				batch.addLocalUsers(&ib, restore)
			}
		}
	}
	return commitInboundsSettingsBatch(tx, writes)
}
