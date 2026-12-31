package service

import (
	"testing"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
)

func TestBulkReviewApply(t *testing.T) {
	setupBulkDB(t)
	svc := &ClientService{}
	ib := &InboundService{}
	clients := []model.Client{{Email: "alex", ID: "11111111-1111-1111-1111-111111111111", SubID: "demo", Enable: true, TotalGB: 12345, Comment: "preserved", ExpiryTime: 2100000000000}}
	in := mkInbound(t, 22541, model.VLESS, vlessClientsSettings(t, clients))
	if err := svc.SyncInbound(nil, in.Id, clients); err != nil {
		t.Fatal(err)
	}
	n := int64(55555)
	p := BulkReviewPatch{Total: &n, AddDays: 1}
	run := func(v BulkReviewResult) (BulkReviewResult, error) {
		r, _, err := svc.ReviewBulkEdit(ib, []string{"alex"}, nil, p, v.Token, v.Until)
		return r, err
	}
	preview, err := run(BulkReviewResult{})
	if err != nil || preview.Rows[0].Status != "change" || inboundClientByEmail(t, in.Id, "alex").TotalGB != 12345 {
		t.Fatal(preview, err)
	}
	if err := database.GetDB().Model(&model.ClientRecord{}).Where("email = ?", "alex").Update("group_name", "new").Error; err != nil {
		t.Fatal(err)
	}
	if _, err := run(preview); err == nil {
		t.Fatal("stale review accepted")
	}
	preview, err = run(BulkReviewResult{})
	if err != nil {
		t.Fatal(err)
	}
	out, err := run(preview)
	if err != nil || out.Rows[0].Status != "applied" {
		t.Fatal(out, err)
	}
	got := inboundClientByEmail(t, in.Id, "alex")
	if got.TotalGB != n || got.ExpiryTime != 2100086400000 || got.ID != clients[0].ID || got.Comment != "preserved" {
		t.Fatal(got)
	}
	if _, err := run(preview); err == nil {
		t.Fatal("replayed additive edit")
	}
}

func TestBulkReviewSafety(t *testing.T) {
	r := &model.ClientRecord{TotalGB: 100, ExpiryTime: -86400000}
	n := int64(5)
	if reviewRow(r, BulkReviewPatch{Total: &n}, 6, 0).Status != "overQuota" {
		t.Fatal("unsafe reduction")
	}
	if reviewRow(r, BulkReviewPatch{AddDays: 1}, 0, 0).After.Expiry != -172800000 {
		t.Fatal("first-use expiry")
	}
	if reviewRow(r, BulkReviewPatch{AddDays: -1}, 0, 0).Status != "incompatible" {
		t.Fatal("delay converted to unlimited")
	}
	n = 0
	if reviewRow(r, BulkReviewPatch{Total: &n}, 10, 0).After.Total != 0 {
		t.Fatal("explicit clear")
	}
	if (BulkReviewPatch{Total: &n, AddBytes: 1}).validate() == nil {
		t.Fatal("conflicting modes")
	}
}

func TestBulkReviewCountsCrossPanelUsage(t *testing.T) {
	setupBulkDB(t)
	db := database.GetDB()
	if err := db.Create(&model.ClientGlobalTraffic{MasterGuid: "master", Email: "remote", Down: 5000}).Error; err != nil {
		t.Fatal(err)
	}
	used, err := reviewUsage(db, []string{"remote"})
	if err != nil {
		t.Fatal(err)
	}
	cap := int64(4000)
	if row := reviewRow(&model.ClientRecord{Email: "remote"}, BulkReviewPatch{Total: &cap}, used["remote"], 0); row.Status != "overQuota" {
		t.Fatal(row, used)
	}
}

func TestBulkReviewLimitedRenewalAndInvalidDates(t *testing.T) {
	n := 30
	for _, exp := range []int64{0, 253402300799999, -36500 * 86400000, 1<<63 - 1, -1 << 63} {
		row := reviewRow(&model.ClientRecord{TotalGB: 100, ExpiryTime: exp}, BulkReviewPatch{AddDays: 1, AddBytes: 100}, 0, 0)
		if row.Status != "incompatible" || row.After != row.Before {
			t.Fatal(row)
		}
	}
	for _, n = range []int{0, 30} {
		row := reviewRow(&model.ClientRecord{ResetDay: 3, ResetMax: 3}, BulkReviewPatch{Renewal: &n}, 0, 0)
		if row.After.ResetMax != 0 || row.After.Day != 0 || row.After.Interval != n {
			t.Fatal(row)
		}
	}
}

func TestBulkReviewFrozenGroupAndCanonicalName(t *testing.T) {
	setupFrozenGroupBulkDB(t)
	db := database.GetDB()
	svc, ib := &ClientService{}, &InboundService{}
	client := model.Client{Email: "grouped@example.test", Group: "staff", ID: "11111111-1111-1111-1111-111111111111", Enable: true}
	inbound := mkInbound(t, 41001, model.VLESS, clientsSettings(t, []model.Client{client}))
	if err := svc.SyncInbound(nil, inbound.Id, []model.Client{client}); err != nil {
		t.Fatal(err)
	}
	if _, err := database.EnsureClientGroup(db, "vip"); err != nil {
		t.Fatal(err)
	}
	page, err := svc.ListGroupClients(t.Context(), GroupClientPageParams{Group: "staff", Mode: "remove", Freeze: true})
	if err != nil || page.Total != 1 {
		t.Fatal(page, err)
	}
	scope, err := ResolveGroupBulkScope(t.Context(), "staff", page.ScopeToken)
	if err != nil {
		t.Fatal(err)
	}
	group := "VIP"
	patch := BulkReviewPatch{Group: &group}
	preview, _, err := svc.ReviewBulkEdit(ib, nil, scope, patch, "", 0)
	if err != nil || len(preview.Rows) != 1 || preview.Rows[0].After.Group != "vip" {
		t.Fatal(preview, err)
	}
	if err := db.Model(&model.ClientRecord{}).Where("email=?", client.Email).Update("group_name", "outside").Error; err != nil {
		t.Fatal(err)
	}
	if _, _, err := svc.ReviewBulkEdit(ib, nil, scope, patch, preview.Token, preview.Until); err == nil {
		t.Fatal("client outside frozen group was changed")
	}
}

func TestBulkReviewMixedOutcomes(t *testing.T) {
	setupBulkDB(t)
	svc := &ClientService{}
	clients := []model.Client{
		{Email: "alex", ID: "11111111-1111-1111-1111-111111111111", Enable: true, TotalGB: 1000, ExpiryTime: 2100000000000},
		{Email: "sam", ID: "22222222-2222-2222-2222-222222222222", Enable: true, TotalGB: 1000},
	}
	in := mkInbound(t, 22542, model.VLESS, vlessClientsSettings(t, clients))
	if err := svc.SyncInbound(nil, in.Id, clients); err != nil {
		t.Fatal(err)
	}
	run := func(prev BulkReviewResult) BulkReviewResult {
		out, _, err := svc.ReviewBulkEdit(&InboundService{}, []string{"alex", "sam"}, nil, BulkReviewPatch{AddDays: 1, AddBytes: 100}, prev.Token, prev.Until)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	result := run(run(BulkReviewResult{}))
	if len(result.Rows) != 2 || result.Rows[0].Status != "applied" || result.Rows[1].Status != "incompatible" {
		t.Fatal(result)
	}
	if inboundClientByEmail(t, in.Id, "alex").TotalGB != 1100 || inboundClientByEmail(t, in.Id, "sam").TotalGB != 1000 {
		t.Fatal("incompatible client partially updated")
	}
}
