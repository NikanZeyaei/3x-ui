package sub

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/subleak"
)

func TestDiagnosticsRetention(t *testing.T) {
	now := time.Now()
	var h diagnosticHistory
	t.Cleanup(h.close)
	obs := &subscriptionFetchObservation{started: now, key: subscriptionFetchKey("a"), generation: 1, format: "JSON"}
	h.record(obs, "v2rayNG/1.1", now)
	get := func(action string) History {
		got, err := h.access("a", action, 1, now)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if x := get("history"); x.Until != 0 || len(x.Rows) != 0 {
		t.Fatalf("tracked before opt-in: %+v", x)
	}
	get("enable")
	for i := 0; i < 30; i++ {
		h.record(obs, fmt.Sprintf("v2rayNG/1.%d (Secret)", i), now)
	}
	x := get("history")
	if len(x.Rows) != 20 || x.Rows[0].Version != "1.10" || x.Rows[19].App != "v2rayNG" {
		t.Fatal(x)
	}
	h.record(obs, "secret/token", now)
	if got := get("history").Rows[19]; got.App != "Other" || got.Version != "" {
		t.Fatal(got)
	}
	if got := get("clear"); got.Until == 0 || len(got.Rows) != 0 {
		t.Fatal(got)
	}
	h.record(obs, "v2rayNG/1.0", now)
	now = now.Add(24 * time.Hour)
	if got := get("history"); got.Until != 0 || len(got.Rows) != 0 {
		t.Fatal(got)
	}
	get("enable")
	h.record(obs, "v2rayNG/1.0", now)
	get("disable")
	if got := get("history"); got.Until != 0 || len(got.Rows) != 0 {
		t.Fatal(got)
	}
	get("enable")
	if got, _ := h.access("a", "history", 2, now); got.Until != 0 {
		t.Fatal("tracking crossed database replacement")
	}
	for i := range historyMaxSubscriptions {
		if _, err := h.access(fmt.Sprint(i), "enable", 2, now); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := h.access("overflow", "enable", 2, now); err != ErrDiagnosticCapacity {
		t.Fatalf("capacity error = %v", err)
	}
}

func TestDiagnosticsPreviewAndFetch(t *testing.T) {
	initSubFetchDB(t)
	const subID = "redacted-test-token"
	seedSubInbound(t, subID, "active", 40101, 1, wsTLSStream)
	hidden := seedSubInbound(t, subID, "hidden", 40102, 2, wsTLSStream)
	blocked := seedSubInbound(t, subID, "blocked", 40103, 3, wsTLSStream)
	if err := database.GetDB().Model(hidden).Update("exclude_from_sub", true).Error; err != nil {
		t.Fatal(err)
	}
	seedHost(t, &model.Host{InboundId: blocked.Id, SortOrder: 1, Remark: "test", Address: "hidden.example", Port: 443, Security: "tls", ExcludeFromSubTypes: []string{"raw", "json", "clash"}})
	router := gin.New()
	leaks := 0
	a := NewSUBController(router.Group("/"), WithSUBPath("/sub/"), WithSUBJsonPath("/json/"), WithSUBClashPath("/clash/"),
		WithSUBEncryption(true), WithSUBClashEnabled(true), WithSUBClashAutoDetect(true), WithSUBClashUserAgentRegex("(?i)mihomo"),
		WithSUBJsonEnabled(true), WithSUBJsonAutoDetect(true), WithSUBJsonUserAgentRegex("(?i)happ|mihomo"),
		WithSUBLeakObserver(func(subleak.Key, string, func() subleak.Labels) { leaks++ }, ""))
	t.Cleanup(a.Close)
	s := &Server{sub: a, ctx: t.Context()}
	call := func(action, ua string) Diagnostics {
		result, err := s.SubscriptionDiagnostics(t.Context(), subID, action, ua, SubscriptionDownloadTarget{RequestHost: "panel.example"})
		if err != nil {
			t.Fatalf("%s %s: %v", action, ua, err)
		}
		b, _ := json.Marshal(result)
		for _, token := range []string{"11111111", "active@e", "secret", subID, "203.0.113.5", "hidden.example", "vless://"} {
			if strings.Contains(string(b), token) {
				t.Fatalf("private data %s leaked in %s", token, b)
			}
		}
		return result
	}
	call("enable", "")
	for ua, want := range map[string]string{"Happ/4.0": "JSON", "Mihomo/1.19": "Clash", "v2rayNG/1.10": "Base64", "Loon/3.2": "Loon"} {
		r := call("preview", ua)
		p := r.Preview
		if p.Format != want || p.Entries < 1 || len(p.Inbounds) != 3 || p.Inbounds[0].Generated != 1 || p.Inbounds[1].Reason != "hidden" || p.Inbounds[2].Reason != "hosts" || leaks != 0 || len(r.History.Rows) != 0 {
			b, _ := json.Marshal(r)
			t.Fatalf("%s: %s, leaks %d", ua, b, leaks)
		}
	}
	a.subJsonService.routingRules = "https://example.invalid/remote-routing.json"
	if p := call("preview", "Happ/4.0").Preview; p.RemoteSkipped != 1 || p.Format != "JSON" {
		t.Fatal(p)
	}
	a.subIncyEnableRouting = true
	a.subIncyRoutingRules = "https://example.invalid/routing"
	if p := call("preview", "Incy/1.0").Preview; p.RemoteSkipped != 1 {
		t.Fatal(p)
	}
	for _, method := range []string{"HEAD", "GET"} {
		req := httptest.NewRequest(method, "http://panel.example/sub/"+subID, nil)
		req.Header.Set("User-Agent", "Mihomo/1.19 (secret)")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if method == http.MethodGet && rec.Code != 200 {
			t.Fatal(rec.Code)
		}
	}
	rows := call("history", "").History.Rows
	if len(rows) != 1 || rows[0].Format != "Clash" || rows[0].App != "Mihomo" || rows[0].Version != "1.19" {
		t.Fatal(rows)
	}
}

func TestDiagnosticsNoRemoteFetch(t *testing.T) {
	p := &RenderPreview{}
	ctx := context.WithValue(t.Context(), traceKey{}, p)
	if got := expandEntryContext(ctx, externalLinkEntry{Kind: model.ExternalLinkKindSubscription, Value: "https://example.invalid"}); len(got) != 0 {
		t.Fatal("expanded external subscription")
	}
	if _, _, remote, err := resolveClashRoutingSourceContext(ctx, "https://example.invalid/rules.yaml"); err != nil || !remote || p.RemoteSkipped != 2 {
		t.Fatalf("remote %v count %d err %v", remote, p.RemoteSkipped, err)
	}
}

func TestDiagnosticsIgnoresEarlierInFlightFetch(t *testing.T) {
	var h diagnosticHistory
	t.Cleanup(h.close)
	now := time.Now()
	obs := &subscriptionFetchObservation{started: now, key: subscriptionFetchKey("test"), generation: 1, format: "JSON"}
	for _, action := range []string{"enable", "clear", "disable", "enable"} {
		now = now.Add(time.Second)
		if _, err := h.access("test", action, 1, now); err != nil {
			t.Fatal(err)
		}
		h.record(obs, "v2rayNG/1.1", now)
		got, err := h.access("test", "history", 1, now)
		if err != nil || len(got.Rows) != 0 {
			t.Fatalf("%s admitted an older fetch: %+v %v", action, got, err)
		}
		obs.started = now
	}
	h.record(obs, "v2rayNG/1.1", now)
	got, _ := h.access("test", "history", 1, now)
	if len(got.Rows) != 1 {
		t.Fatal(got)
	}
}

func TestDiagnosticsAppVariants(t *testing.T) {
	for _, ua := range []string{"Clash-Verge/1.7", "Clash Verge/1.7", "HiddifyNext/1.7", "sing-box 1.7"} {
		if r := parseRefresh(ua, "JSON", time.Now()); r.App == "Other" || r.Version != "1.7" {
			t.Fatal(ua, r)
		}
	}
}

func TestDiagnosticsOnlyRemoteSources(t *testing.T) {
	initSubFetchDB(t)
	up := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("vless://11111111-2222-4333-8444-555555555555@external.example.test:443?security=none&type=tcp#external\n"))
	}))
	defer up.Close()
	prev := subscriptionHTTPClient
	subscriptionHTTPClient = up.Client()
	defer func() { subscriptionHTTPClient = prev }()
	c := model.ClientRecord{Email: "r@e", SubID: "remoteonly", Enable: true, UUID: "11111111-1111-1111-1111-111111111111"}
	if err := database.GetDB().Create(&c).Error; err != nil {
		t.Fatal(err)
	}
	if err := database.GetDB().Create(&model.ClientExternalLink{ClientId: c.Id, Kind: model.ExternalLinkKindSubscription, Value: up.URL}).Error; err != nil {
		t.Fatal(err)
	}
	router := gin.New()
	a := NewSUBController(router.Group("/"), WithSUBPath("/sub/"), WithSUBJsonPath("/json/"), WithSUBClashPath("/clash/"), WithSUBClashEnabled(true), WithSUBClashAutoDetect(true), WithSUBClashUserAgentRegex("(?i)mihomo"))
	t.Cleanup(a.Close)
	s := &Server{sub: a, ctx: t.Context()}
	if _, err := s.SubscriptionDiagnostics(t.Context(), "remoteonly", "enable", "", SubscriptionDownloadTarget{RequestHost: "p.example"}); err != nil {
		t.Fatal(err)
	}
	d, err := s.SubscriptionDiagnostics(t.Context(), "remoteonly", "preview", "Mihomo/1.19", SubscriptionDownloadTarget{RequestHost: "p.example"})
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("GET", "http://p.example/sub/remoteonly", nil)
	req.Header.Set("User-Agent", "Mihomo/1.19")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	h, err := s.SubscriptionDiagnostics(t.Context(), "remoteonly", "history", "", SubscriptionDownloadTarget{})
	if err != nil || rec.Code != http.StatusOK || len(h.History.Rows) != 1 || h.History.Rows[0].Format != "Clash" {
		t.Fatal(rec.Code, h, err)
	}
	if p := d.Preview; p.Format != "Clash" || !p.EntriesUnknown || p.RemoteSkipped != 1 || len(p.Rules) != 1 {
		t.Fatal(p)
	}
}
