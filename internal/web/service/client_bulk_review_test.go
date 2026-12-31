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
