package service

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/xray"
)

func queueTestPlan(t *testing.T, expiry, used int64) NextPlanRequest {
	t.Helper()
	setupBulkDB(t)
	db := database.GetDB()
	client := model.Client{Email: "next@example", ID: "11111111-1111-1111-1111-111111111111", Enable: true, Reset: 5, ExpiryTime: expiry, TotalGB: 1000}
	clients := []model.Client{client}
	svc := &InboundService{}
	for _, port := range []int{34567, 34568} {
		ib := mkInbound(t, port, model.VLESS, clientsSettings(t, clients))
		if err := svc.clientService.SyncInbound(nil, ib.Id, clients); err != nil {
			t.Fatal(err)
		}
		if port == 34567 {
			if err := db.Create(&xray.ClientTraffic{Email: client.Email, InboundId: ib.Id, Enable: true, Reset: 5, ExpiryTime: expiry, Total: 1000, Down: used}).Error; err != nil {
				t.Fatal(err)
			}
		}
	}
	state, err := svc.clientService.NextPlan(client.Email)
	if err != nil {
		t.Fatal(err)
	}
	req := NextPlanRequest{Email: client.Email, ClientID: state.ClientID, Action: "queue", NextPlanTerms: NextPlanTerms{Bytes: 2000, Days: 7, Carry: true}}
	if err := svc.ChangeNextPlan(req); err != nil {
		t.Fatal(err)
	}
	state, err = svc.clientService.NextPlan(req.Email)
	if err != nil || state.Plan == nil {
		t.Fatalf("missing queue %+v %v", state, err)
	}
	req.ExpectedID = state.Plan.ID
	return req
}

func TestNextPlanAutomatic(t *testing.T) {
	now := time.Now().UnixMilli()
	for _, tc := range []struct {
		name               string
		expiry, used, want int64
	}{
		{"expiry with carry", now - 3600000, 700, 2300},
		{"quota", now + 3600000, 1100, 2000},
		{"both", now - 3600000, 1000, 2000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := queueTestPlan(t, tc.expiry, tc.used)
			db := database.GetDB()
			svc := &InboundService{}
			for range 2 {
				if _, _, _, _, err := svc.maintainTrafficLockedContext(context.Background()); err != nil {
					t.Fatal(err)
				}
			}
			state, err := svc.clientService.NextPlan(req.Email)
			if err != nil {
				t.Fatal(err)
			}
			if state.Plan != nil || state.Total != tc.want || state.Used != 0 || state.Recurring || !state.Enabled || state.Expiry < now+7*86400000 {
				t.Fatalf("activated state: %+v", state)
			}
			var inbounds []model.Inbound
			if err := db.Find(&inbounds).Error; err != nil {
				t.Fatal(err)
			}
			if len(inbounds) != 2 {
				t.Fatal("expected two inbounds")
			}
			for i := range inbounds {
				clients, err := svc.GetClients(&inbounds[i])
				if err != nil || len(clients) != 1 || clients[0].TotalGB != tc.want || clients[0].Reset != 0 || clients[0].ExpiryTime != state.Expiry || clients[0].ID != "11111111-1111-1111-1111-111111111111" {
					t.Fatalf("inbound mismatch: %+v %v", clients, err)
				}
			}
			history, err := svc.clientService.GetUsageHistory(req.Email)
			if err != nil || len(history.Windows) != 1 || history.LifetimeDown != tc.used || len(history.Changes) < 4 {
				t.Fatalf("history: %+v %v", history, err)
			}
			req.Action = "activate"
			if err := svc.ChangeNextPlan(req); err == nil {
				t.Fatal("duplicate activation succeeded")
			}
		})
	}
}

func TestNextPlanReplaceCancelAndManualActivation(t *testing.T) {
	req := queueTestPlan(t, time.Now().Add(24*time.Hour).UnixMilli(), 200)
	svc := &InboundService{}
	if _, _, _, renewed, err := svc.maintainTrafficLockedContext(context.Background()); err != nil || len(renewed) > 0 {
		t.Fatalf("early activation %v %v", renewed, err)
	}
	req.Days = 0
	if err := svc.ChangeNextPlan(req); err == nil {
		t.Fatal("invalid duration accepted")
	}
	req.Days = 3
	req.Carry = false
	req.FirstUse = true
	req.Bytes = 300
	if err := svc.ChangeNextPlan(req); err != nil {
		t.Fatal(err)
	}
	req.Action = "cancel"
	if err := svc.ChangeNextPlan(req); err == nil {
		t.Fatal("stale cancellation succeeded")
	}
	state, err := svc.clientService.NextPlan(req.Email)
	if err != nil || state.Plan == nil {
		t.Fatalf("queued state: %+v %v", state, err)
	}
	req.ExpectedID = state.Plan.ID
	if err := svc.ChangeNextPlan(req); err != nil {
		t.Fatal(err)
	}
	state, err = svc.clientService.NextPlan(req.Email)
	if err != nil || state.Plan != nil || state.Used != 200 || !state.Recurring {
		t.Fatalf("cancelled state: %+v %v", state, err)
	}
	req.Action = "queue"
	req.ExpectedID = ""
	if err := svc.ChangeNextPlan(req); err != nil {
		t.Fatal(err)
	}
	state, err = svc.clientService.NextPlan(req.Email)
	if err != nil || state.Plan == nil {
		t.Fatalf("missing plan: %+v %v", state, err)
	}
	req.ExpectedID = state.Plan.ID
	req.Action = "activate"
	if err := svc.ChangeNextPlan(req); err != nil {
		t.Fatal(err)
	}
	state, err = svc.clientService.NextPlan(req.Email)
	if err != nil || state.Expiry != -3*86400000 || state.Used != 0 || state.Total != 300 || state.Plan != nil {
		t.Fatalf("manual state: %+v %v", state, err)
	}
}

func TestNextPlanPausedAndProtected(t *testing.T) {
	req := queueTestPlan(t, time.Now().Add(-time.Hour).UnixMilli(), 1200)
	db := database.GetDB()
	if err := db.Model(&xray.ClientTraffic{}).Where("email = ?", req.Email).Updates(map[string]any{"enable": false, "switched_off": true, "reset": 0}).Error; err != nil {
		t.Fatal(err)
	}
	svc := &InboundService{}
	if _, _, _, _, err := svc.maintainTrafficLockedContext(context.Background()); err != nil {
		t.Fatal(err)
	}
	if n, _, err := svc.clientService.DelDepleted(svc); err != nil || n != 0 {
		t.Fatalf("cleanup removed %d %v", n, err)
	}
	req.Action = "activate"
	if err := svc.ChangeNextPlan(req); err == nil {
		t.Fatal("disabled client activated")
	}
	state, err := svc.clientService.NextPlan(req.Email)
	if err != nil || state.Plan == nil || state.Enabled || state.Used != 1200 {
		t.Fatalf("paused state: %+v %v", state, err)
	}
}

func TestNextPlanBrokenBindingRollsBack(t *testing.T) {
	req := queueTestPlan(t, time.Now().Add(time.Hour).UnixMilli(), 1000)
	db := database.GetDB()
	var original model.Inbound
	if err := db.Where("port=?", 34568).First(&original).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&model.Inbound{}).Where("port = ?", 34568).UpdateColumn("settings", `{"clients":[]}`).Error; err != nil {
		t.Fatal(err)
	}
	svc := &InboundService{}
	if _, _, _, _, err := svc.maintainTrafficLockedContext(context.Background()); err != nil {
		t.Fatal(err)
	}
	state, err := svc.clientService.NextPlan(req.Email)
	if err != nil || state.Plan == nil || state.Total != 1000 || state.Used != 1000 || !state.Enabled {
		t.Fatalf("failed plan leaked through or blocked retry: %+v %v", state, err)
	}
	var traffic xray.ClientTraffic
	if err := db.Where("email=?", req.Email).First(&traffic).Error; err != nil || traffic.Enable {
		t.Fatal("cutoff not enforced", err)
	}
	if err := db.Model(&model.Inbound{}).Where("port=?", 34568).UpdateColumn("settings", original.Settings).Error; err != nil {
		t.Fatal(err)
	}
	if _, _, _, _, err := svc.maintainTrafficLockedContext(context.Background()); err != nil {
		t.Fatal(err)
	}
	state, err = svc.clientService.NextPlan(req.Email)
	if err != nil || state.Plan != nil || state.Total != 2000 || !state.Enabled {
		t.Fatal("did not recover", state, err)
	}
}

func TestNextPlanMissingTraffic(t *testing.T) {
	req := queueTestPlan(t, time.Now().Add(time.Hour).UnixMilli(), 100)
	if err := database.GetDB().Where("email=?", req.Email).Delete(&xray.ClientTraffic{}).Error; err != nil {
		t.Fatal(err)
	}
	svc := &InboundService{}
	state, err := svc.clientService.NextPlan(req.Email)
	if err != nil || state.Plan == nil || state.Enabled {
		t.Fatalf("lost pending plan %+v %v", state, err)
	}
	if err := svc.ChangeNextPlan(req); err == nil {
		t.Fatal("replaced plan without a traffic record")
	}
	req.Action = "cancel"
	if err := svc.ChangeNextPlan(req); err != nil {
		t.Fatal(err)
	}
}

func TestNextPlanRecoverInvalidSnapshot(t *testing.T) {
	req := queueTestPlan(t, time.Now().Add(time.Hour).UnixMilli(), 100)
	db := database.GetDB()
	if err := db.Table("clients").Where("id=?", req.ClientID).UpdateColumn("next_plan", "invalid").Error; err != nil {
		t.Fatal(err)
	}
	svc := &InboundService{}
	state, err := svc.clientService.NextPlan(req.Email)
	if err != nil || state.Plan == nil || state.Plan.valid() {
		t.Fatal(state, err)
	}
	req.Action = "cancel"
	if err := svc.ChangeNextPlan(req); err == nil {
		t.Fatal("stale cancel cleared a different plan")
	}
	req.ExpectedID = state.Plan.ID
	if err := svc.ChangeNextPlan(req); err != nil {
		t.Fatal(err)
	}
}

func TestNextPlanNodeUsageAndPendingReset(t *testing.T) {
	req := queueTestPlan(t, time.Now().Add(time.Hour).UnixMilli(), 100)
	db := database.GetDB()
	node := model.Node{Name: "remote", Address: "127.0.0.1", Port: 2096, Enable: true, Status: "offline"}
	if err := db.Create(&node).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&model.Inbound{}).Where("port=?", 34568).UpdateColumn("node_id", node.Id).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.NodeClientTraffic{Email: req.Email, NodeId: node.Id, Down: 600}).Error; err != nil {
		t.Fatal(err)
	}
	req.Action = "activate"
	svc := &InboundService{}
	var status ClientNodeApplyResponse
	if err := svc.ChangeNextPlanWithStatus(req, &status); err != nil {
		t.Fatal(err)
	}
	if !status.NodePending {
		t.Fatal("missing pending node status")
	}
	state, err := svc.clientService.NextPlan(req.Email)
	if err != nil || state.Total != 2400 || state.Used != 0 || state.Plan != nil {
		t.Fatal(state, err)
	}
	var count int64
	if err := db.Model(&model.NodePendingReset{}).Where("email=? AND node_id=?", req.Email, node.Id).Count(&count).Error; err != nil || count != 1 {
		t.Fatal(count, err)
	}
	if err := db.First(&node, node.Id).Error; err != nil || !node.ConfigDirty {
		t.Fatal("node not marked pending", err)
	}
}

func TestNextPlanStaleEditor(t *testing.T) {
	req := queueTestPlan(t, time.Now().Add(time.Hour).UnixMilli(), 1000)
	svc := &InboundService{}
	rec, err := svc.clientService.GetByID(req.ClientID)
	if err != nil || rec.SnapshotRevision == "" {
		t.Fatal("missing edit revision", err)
	}
	detail, err := svc.clientService.BuildClientPayloads(svc, []*model.ClientRecord{rec})
	if err != nil || len(detail) != 1 {
		t.Fatal(err)
	}
	payload, err := json.Marshal(detail[0])
	if err != nil {
		t.Fatal(err)
	}
	var form struct {
		EditRevision string `json:"editRevision"`
	}
	if err := json.Unmarshal(payload, &form); err != nil || form.EditRevision == "" {
		t.Fatal("missing revision", err)
	}
	body := []byte(`{"totalGB":1000,"reset":5,"editRevision":"` + form.EditRevision + `"}`)
	req.Action = "activate"
	if err := svc.ChangeNextPlan(req); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.clientService.UpdateByEmailJSON(svc, req.Email, body); err == nil || !strings.Contains(err.Error(), "editor opened") {
		t.Fatal("accepted stale save", err)
	}
	state, err := svc.clientService.NextPlan(req.Email)
	if err != nil || state.Total != 2000 || state.Recurring || state.Plan != nil {
		t.Fatal(state, err)
	}
}

func TestNextPlanNodeReportedCutoff(t *testing.T) {
	f := newRenewalFixture(t, initTrafficTestDB(t))
	future := time.Now().Add(48 * time.Hour).UnixMilli()
	for _, m := range []any{&xray.ClientTraffic{}, &model.ClientRecord{}} {
		if err := f.db.Model(m).Where("email = ?", f.email).UpdateColumns(map[string]any{"expiry_time": future, "enable": true}).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := f.db.Model(&model.Inbound{}).Where("1 = 1").Update("settings", f.settings(future, true)).Error; err != nil {
		t.Fatal(err)
	}
	f.report(t, xray.ClientTraffic{Up: 1, ExpiryTime: future})
	state, err := f.svc.clientService.NextPlan(f.email)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.svc.ChangeNextPlan(NextPlanRequest{Email: f.email, ClientID: state.ClientID, Action: "queue", NextPlanTerms: NextPlanTerms{Bytes: 1 << 40, Days: 7}}); err != nil {
		t.Fatal(err)
	}
	f.cleanNodes(t)
	f.reportCutOff(t, xray.ClientTraffic{Up: renewalQuota + 5, ExpiryTime: future})
	f.maintain(t)
	f.maintain(t)
	state, err = f.svc.clientService.NextPlan(f.email)
	if err != nil || !state.Enabled || state.Plan != nil || state.Total != 1<<40 || state.Used != 0 {
		t.Fatal(state, err)
	}
}

func TestNextPlanQueuedAfterCutoff(t *testing.T) {
	req := queueTestPlan(t, time.Now().Add(time.Hour).UnixMilli(), 2000)
	svc := &InboundService{}
	req.Action = "cancel"
	if err := svc.ChangeNextPlan(req); err != nil {
		t.Fatal(err)
	}
	maintain := func() {
		if _, _, _, _, err := svc.maintainTrafficLockedContext(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	maintain()
	if readTraffic(t, database.GetDB(), req.Email).Enable {
		t.Fatal("fixture still enabled")
	}
	req.Action = "queue"
	req.ExpectedID = ""
	if err := svc.ChangeNextPlan(req); err != nil {
		t.Fatal(err)
	}
	if err := database.GetDB().Model(&xray.ClientTraffic{}).Where("email=?", req.Email).UpdateColumn("expiry_time", time.Now().UnixMilli()-1000).Error; err != nil {
		t.Fatal(err)
	}
	maintain()
	maintain()
	state, err := svc.clientService.NextPlan(req.Email)
	if err != nil || !state.Enabled || state.Plan != nil || state.Total != 2000 || state.Recurring || state.Used != 0 {
		t.Fatal(state, err)
	}
}
