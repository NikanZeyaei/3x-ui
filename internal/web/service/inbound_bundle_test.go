package service

import (
	"errors"
	"slices"
	"testing"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
)

func bundleFixtures(t *testing.T) (model.InboundBundle, int, int) {
	t.Helper()
	setupBulkDB(t)
	source := []model.Client{{Email: "alex", ID: "11111111-1111-1111-1111-111111111111", SubID: "original", Enable: true, TotalGB: 12345, ExpiryTime: 2000000000000}}
	first := mkInbound(t, 22341, model.VLESS, vlessClientsSettings(t, source))
	second := mkInbound(t, 22342, model.VLESS, vlessClientsSettings(t, []model.Client{}))
	third := mkInbound(t, 22343, model.VLESS, vlessClientsSettings(t, []model.Client{}))
	if err := (&ClientService{}).SyncInbound(nil, first.Id, source); err != nil {
		t.Fatal(err)
	}
	state, err := ListInboundBundles()
	if err != nil || len(state.Clients) != 1 || len(state.Inbounds) != 3 {
		t.Fatalf("catalog: %+v %v", state, err)
	}
	return model.InboundBundle{Name: "Travel", ClientIDs: []int{state.Clients[0].ID}, InboundIDs: []int{first.Id, second.Id}}, second.Id, third.Id
}

func saveBundle(t *testing.T, b model.InboundBundle, del bool, add, remove int) model.InboundBundle {
	t.Helper()
	change := BundleChange{Bundle: b, Delete: del}
	preview, err := PreviewInboundBundle(change)
	if err != nil || preview.Attach != add || preview.Detach != remove {
		t.Fatalf("preview: %+v %v", preview, err)
	}
	change.Token = preview.Token
	result, err := ApplyInboundBundle(change, nil)
	if err != nil || result.Failed != 0 || len(result.Errors) != 0 {
		t.Fatalf("apply: %+v %v", result, err)
	}
	list, err := ListInboundBundles()
	if err != nil || list.Pending != 0 {
		t.Fatalf("remaining: %+v %v", list, err)
	}
	for _, row := range list.Bundles {
		if row.Name == b.Name {
			if del {
				t.Fatal("bundle was not deleted")
			}
			return row
		}
	}
	if !del {
		t.Fatalf("missing %s", b.Name)
	}
	return b
}

func TestInboundBundlesOverlapManualAndPause(t *testing.T) {
	b, second, third := bundleFixtures(t)
	first := b.InboundIDs[0]
	b = saveBundle(t, b, false, 1, 0)
	other := saveBundle(t, model.InboundBundle{Name: "Work", ClientIDs: b.ClientIDs, InboundIDs: []int{second, third, third}}, false, 1, 0)
	b.Paused = true
	b = saveBundle(t, b, false, 0, 0)
	saveBundle(t, other, true, 0, 2)
	b.Paused = false
	b = saveBundle(t, b, false, 1, 0)
	b.InboundIDs = []int{third}
	b = saveBundle(t, b, false, 1, 1)
	saveBundle(t, b, true, 0, 1)
	svc := ClientService{}
	ids, err := svc.GetInboundIdsForRecord(b.ClientIDs[0])
	if err != nil || !slices.Equal(ids, []int{first}) {
		t.Fatalf("manual links: %v %v", ids, err)
	}
	rec, err := svc.GetRecordByEmail(nil, "alex")
	if err != nil || rec.SubID != "original" || rec.UUID != "11111111-1111-1111-1111-111111111111" || rec.TotalGB != 12345 || rec.ExpiryTime != 2000000000000 {
		t.Fatalf("credential or quota changed: %+v %v", rec, err)
	}
}

func TestInboundBundlesReconcileAfterInterruptedSave(t *testing.T) {
	b, second, _ := bundleFixtures(t)
	if err := database.GetDB().Create(&b).Error; err != nil {
		t.Fatal(err)
	}
	ReconcileInboundBundles()
	ReconcileInboundBundles()
	var link model.ClientInbound
	if err := database.GetDB().Where("client_id=? AND inbound_id=?", b.ClientIDs[0], second).First(&link).Error; err != nil || !link.BundleManaged {
		t.Fatalf("link %+v %v", link, err)
	}
	svc := ClientService{}
	ib := &InboundService{}
	if _, _, err := svc.BulkDetach(ib, []string{"alex"}, []int{second}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := svc.BulkAttach(ib, []string{"alex"}, []int{second}); err != nil {
		t.Fatal(err)
	}
	saveBundle(t, b, true, 0, 0)
	ids, err := svc.GetInboundIdsForRecord(b.ClientIDs[0])
	if err != nil || !slices.Contains(ids, second) {
		t.Fatalf("new manual membership removed %v %v", ids, err)
	}
}

func TestInboundBundlesRejectStalePreview(t *testing.T) {
	b, second, _ := bundleFixtures(t)
	change := BundleChange{Bundle: b}
	preview, err := PreviewInboundBundle(change)
	if err != nil {
		t.Fatal(err)
	}
	change.Token = preview.Token
	if _, _, err := (&ClientService{}).BulkAttach(&InboundService{}, []string{"alex"}, []int{second}); err != nil {
		t.Fatal(err)
	}
	if _, err = ApplyInboundBundle(change, nil); !errors.Is(err, errBundleChanged) {
		t.Fatalf("stale preview accepted: %v", err)
	}
	b.ClientIDs = []int{98765}
	if _, err = PreviewInboundBundle(BundleChange{Bundle: b}); err == nil {
		t.Fatal("unknown user accepted")
	}
}

func TestInboundBundlesOfflineNodeDefersDelivery(t *testing.T) {
	b, _, _ := bundleFixtures(t)
	startSerializedWriter(t)
	useTestRuntimeManager(t)
	fake := newFakeNodeHTTP(t)
	inbound := realNodeInbound(t, fake, 53820, []model.Client{})
	db := database.GetDB()
	if err := db.Model(&model.Node{}).Where("id=?", *inbound.NodeID).Update("status", "offline").Error; err != nil {
		t.Fatal(err)
	}
	b.InboundIDs = []int{inbound.Id}
	change := BundleChange{Bundle: b}
	preview, err := PreviewInboundBundle(change)
	if err != nil {
		t.Fatal(err)
	}
	change.Token = preview.Token
	result, err := ApplyInboundBundle(change, nil)
	if err != nil {
		t.Fatal(err)
	}
	if result.Failed != 0 || result.ClientNodeApplyResponse == nil || !result.NodePending || fake.hitCount("/clients/add") != 0 {
		t.Fatalf("offline apply: %+v", result)
	}
	var node model.Node
	if err := db.First(&node, *inbound.NodeID).Error; err != nil || !node.ConfigDirty {
		t.Fatalf("pending delivery not queued: %v", err)
	}
}

func TestInboundBundleRejectsChangedDestination(t *testing.T) {
	b, second, _ := bundleFixtures(t)
	change := BundleChange{Bundle: b}
	preview, err := PreviewInboundBundle(change)
	if err != nil {
		t.Fatal(err)
	}
	change.Token = preview.Token
	if err := database.GetDB().Model(&model.Inbound{}).Where("id=?", second).Update("tag", "new-destination").Error; err != nil {
		t.Fatal(err)
	}
	if _, err = ApplyInboundBundle(change, nil); !errors.Is(err, errBundleChanged) {
		t.Fatalf("changed destination accepted: %v", err)
	}
}

func TestInboundBundleRepairsDrift(t *testing.T) {
	b, second, _ := bundleFixtures(t)
	b = saveBundle(t, b, false, 1, 0)
	if err := database.GetDB().Model(&model.Inbound{}).Where("id=?", second).Update("settings", vlessClientsSettings(t, []model.Client{})).Error; err != nil {
		t.Fatal(err)
	}
	saveBundle(t, b, true, 0, 1)
}

func TestInboundBundleOneBadClientDoesNotBlockChunk(t *testing.T) {
	b, second, _ := bundleFixtures(t)
	bad := model.ClientRecord{Email: "invalid", UUID: "xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx", Enable: true}
	if err := database.GetDB().Create(&bad).Error; err != nil {
		t.Fatal(err)
	}
	b.InboundIDs = []int{second}
	b.ClientIDs = append(b.ClientIDs, bad.Id)
	change := BundleChange{Bundle: b}
	preview, err := PreviewInboundBundle(change)
	if err != nil {
		t.Fatal(err)
	}
	change.Token = preview.Token
	result, err := ApplyInboundBundle(change, nil)
	if err != nil || result.Failed != 1 {
		t.Fatalf("result %+v err %v", result, err)
	}
	var links []model.ClientInbound
	if err := database.GetDB().Where("inbound_id=? AND bundle_managed=?", second, true).Find(&links).Error; err != nil || len(links) != 1 || links[0].ClientId != b.ClientIDs[0] {
		t.Fatal(links, err)
	}
}

func TestInboundBundleManualGrantSurvivesDeletion(t *testing.T) {
	for _, bulk := range []bool{false, true} {
		b, second, _ := bundleFixtures(t)
		b = saveBundle(t, b, false, 1, 0)
		svc := &ClientService{}
		var err error
		if bulk {
			_, _, err = svc.BulkAttach(&InboundService{}, []string{"alex"}, []int{second})
		} else {
			_, err = svc.Attach(&InboundService{}, b.ClientIDs[0], []int{second})
		}
		if err != nil {
			t.Fatal(err)
		}
		saveBundle(t, b, true, 0, 0)
		ids, err := svc.GetInboundIdsForRecord(b.ClientIDs[0])
		if err != nil || !slices.Contains(ids, second) {
			t.Fatal(ids, err)
		}
	}
}

func TestInboundBundleDeferredApply(t *testing.T) {
	b, _, _ := bundleFixtures(t)
	change := BundleChange{Bundle: b}
	preview, err := PreviewInboundBundle(change)
	if err != nil {
		t.Fatal(err)
	}
	change.Token = preview.Token
	var pending int
	result, err := ApplyInboundBundle(change, func() {
		list, err := ListInboundBundles()
		if err != nil || len(list.Bundles) != 1 {
			t.Fatal(list, err)
		}
		pending = list.Pending
	})
	if err != nil || result.Failed != 0 || pending != 1 {
		t.Fatal(result, err, pending)
	}
	if ReconcileInboundBundles() {
		t.Fatal("unexpected second change")
	}
}
