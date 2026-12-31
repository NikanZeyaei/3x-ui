package controller

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/sub"
	"github.com/mhsanaei/3x-ui/v3/internal/xray"
)

func TestSubscriptionDiagnosticsAuthAndDevices(t *testing.T) {
	f := newSubscriptionDownloadFixture(t, nil)
	seedControllerSubClient(t, "private-key", "diagnostics@e", 2)
	var client model.ClientRecord
	db := database.GetDB()
	if err := db.Where("sub_id = ?", "private-key").First(&client).Error; err != nil {
		t.Fatal(err)
	}
	send := func(token, action string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/panel/api/clients/subscription/diagnostics", strings.NewReader(fmt.Sprintf("id=%d&action=%s&userAgent=v2rayNG", client.Id, action)))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Host = "panel.example.test:2053"
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		f.engine.ServeHTTP(rec, req)
		return rec
	}
	if send("", "enable").Code == 200 {
		t.Fatal("anonymous access")
	}
	for _, scope := range []string{model.ApiScopeMonitor, model.ApiScopeNodeSync, model.ApiScopeNodeAdmin} {
		if send(mintSubscriptionTestToken(t, "token-"+scope, scope), "enable").Code != 403 {
			t.Fatalf("scope %s accepted", scope)
		}
	}
	if send(f.adminToken, "bad").Code != 400 {
		t.Fatal("invalid request accepted")
	}
	rec := send(f.adminToken, "preview")
	var msg struct {
		Success bool
		Obj     sub.Diagnostics
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &msg); err != nil || !msg.Success || msg.Obj.Preview == nil || msg.Obj.Preview.Slots.Limit != 2 || msg.Obj.Preview.Slots.Registered != 0 || strings.Contains(rec.Body.String(), "private-key") || !strings.Contains(rec.Header().Get("Cache-Control"), "no-store") {
		t.Fatalf("preview response %d %s", rec.Code, rec.Body.String())
	}
	var count int64
	if err := db.Model(&model.ClientHwid{}).Count(&count).Error; err != nil || count != 0 {
		t.Fatal("preview registered a device")
	}
	var traffic xray.ClientTraffic
	if err := db.Where("email = ?", client.Email).First(&traffic).Error; err != nil || traffic.LastSubFetch != 0 {
		t.Fatal("preview recorded a fetch")
	}
}
