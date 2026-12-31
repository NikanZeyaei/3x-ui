package controller

import (
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/dbtest"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
)

func TestClientPresetRoundTrip(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x.db"))
	if err := database.GetDB().Create(&model.Inbound{Id: 1, Protocol: model.VLESS, Tag: "sample"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := database.GetDB().Create(&model.Inbound{Id: 2, Tag: "unsupported", Protocol: "http", Port: 5421}).Error; err != nil {
		t.Fatal(err)
	}
	r := gin.New()
	(&ClientController{}).registerClientPresets(r.Group(""))
	call := func(method, path, body string, success bool) string {
		t.Helper()
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(body)))
		var got struct{ Success bool }
		if json.Unmarshal(w.Body.Bytes(), &got) != nil || got.Success != success {
			t.Fatalf("%s %s: %s", method, path, w.Body)
		}
		return w.Body.String()
	}
	body := `{"name":"Trial","policy":{"inboundIds":[1],"start":"first","days":1,"trafficReset":"never","trafficResetDay":1,"password":"NEVER_SAVE","email":"NEVER_SAVE"}}`
	call("POST", "/presets", body, true)
	call("POST", "/presets", body, false)
	call("POST", "/presets", strings.Replace(body, "[1]", "[42]", 1), false)
	call("POST", "/presets", strings.ReplaceAll(strings.Replace(body, "Trial", "Invalid", 1), `"days":1`, `"days":1,"prefix":"bad name"`), false)
	call("POST", "/presets", strings.Replace(strings.Replace(body, "[1]", "[2]", 1), "Trial", "Bad", 1), false)
	call("POST", "/presets", strings.Replace(body, `"name":"Trial"`, `"id":1,"name":"Trial 2"`, 1), true)
	got := call("GET", "/presets", "", true)
	if !strings.Contains(got, "Trial 2") || strings.Contains(got, "NEVER_SAVE") {
		t.Fatal(got)
	}
	call("POST", "/presets/delete", `{"id":1}`, true)
	if strings.Contains(call("GET", "/presets", "", true), "Trial") {
		t.Fatal("preset survived deletion")
	}
}
