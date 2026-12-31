package sub

import (
	"context"
	"strings"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/util/common"
	"github.com/mhsanaei/3x-ui/v3/internal/web/service"
)

// Diagnostics describes a standard subscription URL requested by an app.
// The response contains identifiers and counts only, never rendered material.
type Diagnostics struct {
	History History        `json:"history"`
	Preview *RenderPreview `json:"preview,omitempty"`
}

type InboundPreview struct {
	nodeID      *int
	NodeWarning string         `json:"nodeWarning,omitempty"`
	ID          int            `json:"id"`
	Protocol    model.Protocol `json:"protocol"`
	Reason      string         `json:"reason"`
	Generated   int            `json:"generated"`
}

type RenderPreview struct {
	Format         string                 `json:"format"`
	Rules          []string               `json:"rules"`
	EntriesUnknown bool                   `json:"entriesUnknown,omitempty"`
	Entries        int                    `json:"entries"`
	RemoteSkipped  int                    `json:"remoteSkipped"`
	StatusOnly     bool                   `json:"statusOnly"`
	Inbounds       []*InboundPreview      `json:"inbounds"`
	Slots          service.HwidSlotStatus `json:"slots"`
	Enabled        bool                   `json:"enabled"`
	byID           map[int]*InboundPreview
}

type traceKey struct{}

func traceFrom(ctx context.Context) *RenderPreview {
	if ctx == nil {
		return nil
	}
	p, _ := ctx.Value(traceKey{}).(*RenderPreview)
	return p
}

// Reachability and subscription inclusion are independent. An offline node
// can still contribute a valid configuration.
func (p *RenderPreview) nodeWarnings(nodes map[int]*model.Node) {
	for _, row := range p.Inbounds {
		if row.nodeID == nil {
			continue
		}
		n := nodes[*row.nodeID]
		switch {
		case n == nil:
			row.NodeWarning = "unknown"
		case !n.Enable:
			row.NodeWarning = "disabled"
		case n.Status == "offline":
			row.NodeWarning = "offline"
		case n.XrayState == "error":
			row.NodeWarning = "core"
		}
	}
}

func (p *RenderPreview) filtered(id int, closed bool) {
	if p == nil || !closed {
		return
	}
	if row := p.byID[id]; row != nil && row.Generated == 0 && row.Reason == "unsupported" {
		row.Reason = "hosts"
	}
}

func (p *RenderPreview) generated(id, n int) {
	if p == nil || n <= 0 {
		return
	}
	if row := p.byID[id]; row != nil && row.Reason != "hidden" {
		row.Generated += n
		row.Reason = "included"
	}
}

func standardFormat(encrypt, loon bool) string {
	if loon {
		return "Loon"
	}
	if encrypt {
		return "Base64"
	}
	return "Links"
}

// SubscriptionDiagnostics uses the same shutdown fence as an administrator
// download. Only a deliberate enable/disable/clear action changes tracking.
func (s *Server) SubscriptionDiagnostics(ctx context.Context, subID, action, ua string, target SubscriptionDownloadTarget) (Diagnostics, error) {
	var result Diagnostics
	_, err := s.withRenderer(ctx, func(ctx context.Context, ctrl *SUBController) (string, error) {
		if !service.SubIDValid(subID) {
			return "", ErrSubscriptionInvalidID
		}
		generation := database.ConnectionGeneration()
		var err error
		if action == "preview" {
			result.Preview, err = ctrl.preview(ctx, subID, ua, target)
			if err != nil {
				return "", err
			}
		}
		if generation != database.ConnectionGeneration() {
			return "", ErrSubscriptionUnavailable
		}
		result.History, err = ctrl.history.access(subID, action, generation, time.Now())
		return "", err
	})
	return result, err
}

func (a *SUBController) preview(ctx context.Context, subID, ua string, target SubscriptionDownloadTarget) (*RenderPreview, error) {
	var advertised string
	var err error
	if target.ConfiguredURI != "" {
		advertised, err = parseDownloadOriginHost(target.ConfiguredURI)
		if err != nil {
			return nil, ErrSubscriptionInvalidOrigin
		}
	}
	host := target.RequestHost
	if host == "" {
		host = advertised
	}
	p := &RenderPreview{byID: map[int]*InboundPreview{}, Inbounds: []*InboundPreview{}}
	p.Slots, p.Enabled, err = a.clientService.HwidSlotStatusForSubID(subID)
	if err != nil {
		return nil, err
	}
	var attached []model.Inbound
	err = database.GetDB().WithContext(ctx).Model(&model.Inbound{}).
		Select("id,protocol,enable,exclude_from_sub,node_id").
		Where("id IN (SELECT ci.inbound_id FROM client_inbounds ci JOIN clients c ON c.id = ci.client_id WHERE c.sub_id = ?)", subID).
		Order("sub_sort_index,id").Find(&attached).Error
	if err != nil {
		return nil, err
	}
	var active []int
	if err := database.GetDB().WithContext(ctx).Table("client_inbounds ci").Joins("JOIN clients c ON c.id=ci.client_id").Where("c.sub_id=? AND c.enable=?", subID, true).Distinct().Pluck("ci.inbound_id", &active).Error; err != nil {
		return nil, err
	}
	enabled := map[int]bool{}
	for _, id := range active {
		enabled[id] = true
	}
	for _, in := range attached {
		row := &InboundPreview{nodeID: in.NodeID, ID: in.Id, Protocol: in.Protocol, Reason: "unsupported"}
		if !in.Enable {
			row.Reason = "disabled"
		} else if in.ExcludeFromSub {
			row.Reason = "hidden"
		} else if !enabled[in.Id] {
			row.Reason = "clientDisabled"
		}
		p.Inbounds = append(p.Inbounds, row)
		p.byID[in.Id] = row
	}

	// Match the standard-URL dispatch order in subs, including fallback
	// when a supported format cannot produce a single config. The body is
	// discarded inside this package. Never call the public HWID/fetch gates.
	ctx = context.WithValue(ctx, traceKey{}, p)
	loon := strings.HasPrefix(strings.ToLower(ua), "loon/")
	reset := func() {
		p.Entries = 0
		p.StatusOnly = false
		p.RemoteSkipped = 0
		p.EntriesUnknown = false
		for _, row := range p.Inbounds {
			if row.Reason == "hosts" || row.Reason == "included" {
				row.Reason = "unsupported"
				row.Generated = 0
			}
		}
	}
	if !loon && shouldAutoServeClash(a.subClashAutoDetect, a.clashEnabled, false, ua, a.clashUserAgent) {
		p.Rules = append(p.Rules, "clash")
		_, _, found, err := a.renderClashBody(ctx, subID, host, advertised, "", false, nil, false)
		if err != nil {
			return nil, err
		}
		if found || p.EntriesUnknown {
			p.Format = "Clash"
			return p, nil
		}
		reset()
	}
	if !loon && shouldAutoServeJson(a.jsonAutoDetect, a.jsonEnabled, false, ua, a.jsonUserAgent) {
		p.Rules = append(p.Rules, "json")
		_, _, found, err := a.renderJsonBody(ctx, subID, host, advertised, "", true, nil, false)
		if err != nil {
			return nil, err
		}
		if found || p.EntriesUnknown {
			p.Format = "JSON"
			return p, nil
		}
		reset()
	}
	if loon {
		p.Rules = append(p.Rules, "loon")
	} else {
		p.Rules = append(p.Rules, "default")
	}
	raw, _, _, found, err := a.renderStandardBody(ctx, subID, host, advertised, ua, "", loon, nil, false)
	if err != nil {
		return nil, err
	}
	if found || p.EntriesUnknown {
		if !loon && IsIncyClient(ua) && a.subIncyEnableRouting {
			if _, remote, _ := common.ParseRemoteRoutingURL(a.subIncyRoutingRules); remote {
				p.RemoteSkipped++
			}
		}
		p.Format = standardFormat(a.subEncrypt, loon)
		p.Entries = len(splitLinkLines(strings.TrimPrefix(raw, "[Proxy]\n")))
	} else {
		p.Format = "Empty"
	}
	return p, nil
}
