package service

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/logger"
	"gorm.io/gorm"
)

type BundleChange struct {
	Bundle model.InboundBundle `json:"bundle"`
	Delete bool                `json:"delete"`
	Token  string              `json:"token"`
}

type BundleClient struct {
	ID        int    `json:"id"`
	Email     string `json:"email"`
	GroupName string `json:"group"`
}

type BundleInbound struct {
	SnapshotRevision string         `json:"-"`
	ID               int            `json:"id"`
	Tag              string         `json:"tag"`
	Remark           string         `json:"remark"`
	Protocol         model.Protocol `json:"protocol"`
	NodeID           *int           `json:"nodeId,omitempty"`
}

type BundleList struct {
	Bundles  []model.InboundBundle `json:"bundles"`
	Clients  []BundleClient        `json:"clients"`
	Inbounds []BundleInbound       `json:"inbounds"`
	Pending  int                   `json:"pending"`
}

type BundlePreview struct {
	Attach   int    `json:"attach"`
	Detach   int    `json:"detach"`
	Affected int    `json:"affected"`
	Token    string `json:"token"`
}

type BundleResult struct {
	*ClientNodeApplyResponse
	Deferred bool     `json:"deferred,omitempty"`
	Failed   int      `json:"failed"`
	Errors   []string `json:"errors"`
}

var bundleMu sync.Mutex
var errBundleChanged = errors.New("inbound bundle or memberships changed; refresh and preview again")
var bundleProtocols = []model.Protocol{model.VMESS, model.VLESS, model.Trojan, model.Shadowsocks, model.Hysteria, model.TUIC, model.WireGuard, model.AmneziaWG, model.MTProto, model.MASQUE}

const maxBundlePairs = 100000

type bundlePair struct{ Client, Inbound int }

type bundlePlan struct {
	preview     BundlePreview
	generation  uint64
	add, remove map[int][]BundleClient
}

func ListInboundBundles() (*BundleList, error) {
	var list BundleList
	plan, err := planBundles(database.GetDB(), &list, nil)
	if err != nil {
		return nil, err
	}
	list.Pending = plan.preview.Attach + plan.preview.Detach
	return &list, nil
}

func PreviewInboundBundle(change BundleChange) (*BundlePreview, error) {
	plan, err := planBundles(database.GetDB(), &BundleList{}, &change)
	if err != nil {
		return nil, err
	}
	return &plan.preview, nil
}

func validateBundle(list *BundleList, edit *BundleChange, clients map[int]BundleClient, targets map[int]bool) error {
	b := &edit.Bundle
	index := slices.IndexFunc(list.Bundles, func(other model.InboundBundle) bool { return other.ID == b.ID })
	if b.ID != 0 && (index < 0 || b.Revision != list.Bundles[index].Revision) {
		return errBundleChanged
	}
	if edit.Delete {
		if index < 0 {
			return errBundleChanged
		}
		list.Bundles = slices.Delete(list.Bundles, index, index+1)
		return nil
	}
	b.Name = strings.TrimSpace(b.Name)
	if b.Name == "" || utf8.RuneCountInString(b.Name) > 64 {
		return errors.New("bundle name must contain 1–64 characters")
	}
	for _, other := range list.Bundles {
		if b.ID != other.ID && strings.EqualFold(b.Name, other.Name) {
			return errors.New("an inbound bundle with that name already exists")
		}
	}
	b.ClientIDs = slices.Clone(b.ClientIDs)
	b.InboundIDs = slices.Clone(b.InboundIDs)
	slices.Sort(b.ClientIDs)
	slices.Sort(b.InboundIDs)
	b.ClientIDs = slices.Compact(b.ClientIDs)
	b.InboundIDs = slices.Compact(b.InboundIDs)
	if len(b.InboundIDs) == 0 || len(b.InboundIDs) > 500 || len(b.ClientIDs) > maxBundlePairs/len(b.InboundIDs) {
		return errors.New("choose 1–500 inbounds and at most 100,000 client/inbound pairs")
	}
	for _, id := range b.InboundIDs {
		if !targets[id] {
			return errors.New("unknown or unsupported inbound")
		}
	}
	for _, id := range b.ClientIDs {
		if _, ok := clients[id]; !ok {
			return errors.New("unknown client")
		}
	}
	if index < 0 {
		list.Bundles = append(list.Bundles, *b)
	} else {
		list.Bundles[index] = *b
	}
	return nil
}

// Compute the union before diffing. Manual links satisfy a grant without becoming owned by a bundle.
func planBundles(tx *gorm.DB, list *BundleList, edit *BundleChange) (*bundlePlan, error) {
	plan := &bundlePlan{generation: database.ConnectionGeneration(), add: map[int][]BundleClient{}, remove: map[int][]BundleClient{}}
	if err := tx.Order("id").Find(&list.Bundles).Error; err != nil {
		return nil, err
	}
	if err := tx.Model(&model.ClientRecord{}).Select("id,email,group_name").Order("id").Scan(&list.Clients).Error; err != nil {
		return nil, err
	}
	if err := tx.Model(&model.Inbound{}).Select("id,tag,remark,protocol,node_id,snapshot_revision").Where("protocol IN ?", bundleProtocols).Order("id").Scan(&list.Inbounds).Error; err != nil {
		return nil, err
	}
	clients := map[int]BundleClient{}
	for _, c := range list.Clients {
		clients[c.ID] = c
	}
	targets := map[int]bool{}
	for _, i := range list.Inbounds {
		targets[i.ID] = true
	}
	for i := range list.Bundles {
		b := &list.Bundles[i]
		b.InboundIDs = slices.DeleteFunc(b.InboundIDs, func(id int) bool { return !targets[id] })
		b.ClientIDs = slices.DeleteFunc(b.ClientIDs, func(id int) bool { return clients[id].ID == 0 })
	}
	if edit != nil {
		if err := validateBundle(list, edit, clients, targets); err != nil {
			return nil, err
		}
	}
	needed := map[bundlePair]bool{}
	inboundIDs := map[int]bool{}
	for _, b := range list.Bundles {
		if b.Paused {
			continue
		}
		for _, id := range b.InboundIDs {
			inboundIDs[id] = true
			for _, c := range b.ClientIDs {
				needed[bundlePair{c, id}] = true
			}
		}
	}
	// Ownership travels with the physical membership, so a detached and manually re-added link is safe.
	var links []model.ClientInbound
	if err := tx.Select("inbound_id,client_id").Where("bundle_managed = ?", true).Order("inbound_id, client_id").Find(&links).Error; err != nil {
		return nil, err
	}
	affected := map[int]bool{}
	for _, link := range links {
		k := bundlePair{link.ClientId, link.InboundId}
		if !needed[k] && clients[k.Client].ID != 0 && targets[k.Inbound] {
			plan.remove[k.Inbound] = append(plan.remove[k.Inbound], clients[k.Client])
			plan.preview.Detach++
			affected[k.Client] = true
		}
		delete(needed, k)
	}
	for _, batch := range chunkInts(slices.Sorted(maps.Keys(inboundIDs)), sqlInChunk) {
		if len(needed) == 0 {
			break
		}
		var direct []model.ClientInbound
		if err := tx.Select("inbound_id,client_id").Where("inbound_id IN ? AND bundle_managed = ?", batch, false).Find(&direct).Error; err != nil {
			return nil, err
		}
		for _, l := range direct {
			delete(needed, bundlePair{l.ClientId, l.InboundId})
		}
	}
	for k := range needed {
		plan.add[k.Inbound] = append(plan.add[k.Inbound], clients[k.Client])
		plan.preview.Attach++
		affected[k.Client] = true
	}
	plan.preview.Affected = len(affected)
	if edit != nil {
		for _, c := range plan.add {
			slices.SortFunc(c, func(a, b BundleClient) int { return a.ID - b.ID })
		}
		// A tag, protocol, node or other configuration change can redirect
		// access without changing the number of links in the preview.
		revisions := make(map[int]string)
		for _, inbound := range list.Inbounds {
			if inboundIDs[inbound.ID] || len(plan.remove[inbound.ID]) > 0 {
				revisions[inbound.ID] = inbound.SnapshotRevision
			}
		}
		digest := sha256.New()
		if err := json.NewEncoder(digest).Encode([]any{edit.Bundle, edit.Delete, plan.generation, revisions, list.Bundles, plan.add, plan.remove}); err != nil {
			return nil, err
		}
		plan.preview.Token = fmt.Sprintf("%x", digest.Sum(nil))
	}
	return plan, nil
}

func ApplyInboundBundle(change BundleChange, committed func()) (*BundleResult, error) {
	if !bundleMu.TryLock() {
		return nil, errors.New("another bundle update is in progress, retry shortly")
	}
	defer bundleMu.Unlock()
	end, ok := BeginDatabaseWork()
	if !ok {
		return nil, ErrDatabaseRestoring
	}
	defer end()
	var plan *bundlePlan
	err := runSerializedTx(func(tx *gorm.DB) error {
		var err error
		plan, err = planBundles(tx, &BundleList{}, &change)
		if err != nil {
			return err
		}
		if change.Token == "" || change.Token != plan.preview.Token {
			return errBundleChanged
		}
		b := &change.Bundle
		if change.Delete {
			return tx.Delete(b).Error
		}
		b.Revision = uuid.NewString()
		if b.ID == 0 {
			return tx.Create(b).Error
		}
		return tx.Save(b).Error
	})
	if err != nil {
		return nil, err
	}
	if committed != nil {
		committed()
	}
	return plan.apply(), nil
}

// Saved policy is the durable retry queue. Remote propagation uses the panel's existing node delivery path.
func ReconcileInboundBundles() bool {
	if !bundleMu.TryLock() {
		return false
	}
	defer bundleMu.Unlock()
	end, ok := BeginDatabaseWork()
	if !ok {
		return false
	}
	defer end()
	db := database.GetDB()
	var enabled int
	if err := db.Raw("SELECT 1 WHERE EXISTS (SELECT 1 FROM inbound_bundles) OR EXISTS (SELECT 1 FROM client_inbounds WHERE bundle_managed = ?)", true).Scan(&enabled).Error; err != nil {
		logger.Warning("Inbound bundles: ", err)
		return false
	}
	if enabled == 0 {
		return false
	}
	plan, err := planBundles(db, &BundleList{}, nil)
	if err != nil {
		logger.Warning("Inbound bundles: ", err)
		return false
	}
	result := plan.apply()
	if result.Failed > 0 {
		logger.Warning("Pending inbound bundle changes: ", result.Failed)
	}
	return plan.preview.Attach+plan.preview.Detach > result.Failed
}

func (p *bundlePlan) apply() *BundleResult {
	result := &BundleResult{Errors: []string{}}
	svc := ClientService{}.TrackNodeApplies()
	inbound := &InboundService{}
	for _, attaching := range []bool{false, true} {
		work := p.remove
		if attaching {
			work = p.add
		}
		for _, id := range slices.Sorted(maps.Keys(work)) {
			var applyChunk func([]BundleClient)
			applyChunk = func(batch []BundleClient) {
				emails := make([]string, 0, len(batch))
				svc.bundleWrite = &bundleMutation{generation: p.generation, inbound: id, ids: map[string]int{}}
				for _, c := range batch {
					svc.bundleWrite.ids[c.Email] = c.ID
					emails = append(emails, c.Email)
				}
				var errs []string
				var restart bool
				var err error
				done := 0
				if attaching {
					var r *BulkAttachResult
					r, restart, err = svc.BulkAttach(inbound, emails, []int{id})
					if r != nil {
						errs = r.Errors
						done = len(r.Attached) + len(r.Skipped)
					}
				} else {
					var r *BulkDetachResult
					r, restart, err = svc.BulkDetach(inbound, emails, []int{id})
					if r != nil {
						errs = r.Errors
						done = len(r.Detached) + len(r.Skipped)
					}
				}
				if restart {
					(&XrayService{}).SetToNeedRestart()
				}
				if err != nil {
					errs = append(errs, err.Error())
				}
				// A batch-wide validation error should not starve valid members.
				if done == 0 && len(batch) > 1 && len(errs) > 0 && !errors.Is(err, errBundleChanged) && p.generation == database.ConnectionGeneration() {
					mid := len(batch) / 2
					applyChunk(batch[:mid])
					applyChunk(batch[mid:])
					return
				}
				result.Failed += max(len(batch)-done, 0)
				for _, msg := range errs {
					if len(result.Errors) < 5 {
						result.Errors = append(result.Errors, msg)
					}
				}
			}
			for batch := range slices.Chunk(work[id], 200) {
				applyChunk(batch)
			}
		}
	}
	result.ClientNodeApplyResponse = svc.NodeApplyResponse()
	return result
}

type bundleMutation struct {
	generation uint64
	inbound    int
	ids        map[string]int
}

// Validate the selected IDs at the same commit as the settings and membership update.
func (b *bundleMutation) check(tx *gorm.DB, deltas []inboundClientDelta) error {
	if database.ConnectionGeneration() != b.generation || len(deltas) != 1 || deltas[0].inboundId != b.inbound {
		return errBundleChanged
	}
	d := deltas[0]
	emails := slices.Clone(d.detachEmails)
	for _, c := range d.changed {
		emails = append(emails, c.Email)
	}
	if len(emails) == 0 {
		return nil
	}
	q := tx.Table("clients AS c").Select("c.id,c.email").Where("c.email IN ?", emails)
	if len(d.detachEmails) > 0 {
		q = q.Joins("JOIN client_inbounds AS ci ON ci.client_id=c.id AND ci.inbound_id=? AND ci.bundle_managed=?", b.inbound, true)
	}
	var rows []BundleClient
	if err := q.Scan(&rows).Error; err != nil {
		return err
	}
	if len(rows) != len(emails) {
		return errBundleChanged
	}
	for _, r := range rows {
		if b.ids[r.Email] != r.ID {
			return errBundleChanged
		}
	}
	return nil
}

// An explicit attach is a manual grant, even when a bundle supplied the link
// first. The detach transaction checks ownership again before removing a link.
func (s *ClientService) retainManualLinks(records []*model.ClientRecord, targets []int, generation uint64) error {
	if s.bundleWrite != nil || s.FromNodeSync || len(records) == 0 || len(targets) == 0 {
		return nil
	}
	ids := make([]int, 0, len(records))
	emails := make([]string, 0, len(records))
	for _, r := range records {
		ids = append(ids, r.Id)
		emails = append(emails, r.Email)
	}
	return runSerializedTx(func(tx *gorm.DB) error {
		if generation != database.ConnectionGeneration() {
			return ErrDatabaseRestoring
		}
		var changed bool
		for _, clients := range chunkInts(ids, sqlInChunk) {
			for _, inbounds := range chunkInts(targets, sqlInChunk) {
				res := tx.Model(&model.ClientInbound{}).Where("bundle_managed = ? AND client_id IN ? AND inbound_id IN ?", true, clients, inbounds).UpdateColumn("bundle_managed", false)
				if res.Error != nil {
					return res.Error
				}
				changed = changed || res.RowsAffected > 0
			}
		}
		if changed {
			return newClientAttachBindings(generation, records).check(tx, emails)
		}
		return nil
	})
}
