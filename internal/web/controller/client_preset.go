package controller

import (
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/gin-gonic/gin"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
)

func validatePreset(p *model.ClientPreset) error {
	p.Name = strings.TrimSpace(p.Name)
	v := &p.Policy
	if strings.IndexFunc(v.Prefix+v.Suffix, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) >= 0 {
		return errors.New("client naming patterns cannot contain whitespace or control characters")
	}
	if p.Name == "" || utf8.RuneCountInString(p.Name) > 64 || len(v.Group) > 128 || utf8.RuneCountInString(v.Prefix+v.Suffix) > 96 || strings.ContainsAny(v.Prefix+v.Suffix, "/\\?#\r\n\x00") || len(v.InboundIDs) == 0 || len(v.InboundIDs) > 1000 {
		return errors.New("check preset name, naming pattern and inbound selection")
	}
	if v.TotalGB < 0 || v.TotalGB > 8388607 || v.LimitIP < 0 || v.LimitHWID < 0 || v.Reset < 0 || v.Reset > 36500 || v.ResetMax < 0 || v.ResetDay < 0 || v.ResetDay > 31 || v.ResetWeekday < 0 || v.ResetWeekday > 7 || v.TrafficResetDay < 1 || v.TrafficResetDay > 31 || (v.Reset > 0 && (v.ResetDay > 0 || v.ResetWeekday > 0)) || (v.ResetDay > 0 && v.ResetWeekday > 0) || !slices.Contains([]string{"never", "hourly", "daily", "weekly", "monthly"}, v.TrafficReset) || !slices.Contains([]string{"", "xtls-rprx-vision", "xtls-rprx-vision-udp443"}, v.Flow) {
		return errors.New("invalid preset policy")
	}
	switch v.Start {
	case "first", "now":
		if v.Days < 1.0/86400000 || v.Days > 36500 {
			return errors.New("invalid duration")
		}
		v.Cutoff = 0
	case "fixed":
		if v.Cutoff <= time.Now().UnixMilli() || v.Cutoff > 253402300799999 {
			return errors.New("choose a future cutoff")
		}
		v.Days = 0
	case "never":
		v.Cutoff = 0
		v.Days = 0
	default:
		return errors.New("unknown start mode")
	}
	return nil
}

func (a *ClientController) registerClientPresets(g *gin.RouterGroup) {
	g.GET("/presets", func(c *gin.Context) {
		rows := []model.ClientPreset{}
		err := database.GetDB().WithContext(c).Order("name").Find(&rows).Error
		jsonObj(c, rows, err)
	})
	g.POST("/presets", func(c *gin.Context) {
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 65536)
		var p model.ClientPreset
		if err := c.ShouldBindJSON(&p); err != nil {
			jsonObj(c, nil, err)
			return
		}
		if err := validatePreset(&p); err != nil {
			jsonObj(c, nil, err)
			return
		}
		db := database.GetDB().WithContext(c)
		var n int64
		if err := db.Model(&model.Inbound{}).Where("id IN ? AND protocol IN ?", p.Policy.InboundIDs, []model.Protocol{model.VMESS, model.VLESS, model.Shadowsocks, model.Trojan, model.Hysteria, model.TUIC, model.MTProto, model.WireGuard, model.AmneziaWG, model.MASQUE}).Count(&n).Error; err != nil || int(n) != len(p.Policy.InboundIDs) {
			jsonObj(c, nil, errors.New("select distinct existing inbounds"))
			return
		}
		if p.ID == 0 {
			if err := db.Create(&p).Error; err != nil {
				jsonObj(c, nil, errors.New("could not create preset, use a unique name"))
				return
			}
		} else {
			r := db.Model(&p).Select("Name", "Policy").Updates(&p)
			if r.Error != nil || r.RowsAffected != 1 {
				jsonObj(c, nil, errors.New("could not update preset"))
				return
			}
		}
		jsonObj(c, p, nil)
	})
	g.POST("/presets/delete", func(c *gin.Context) {
		var req struct {
			ID int `json:"id" binding:"required,gt=0"`
		}
		if err := c.ShouldBindJSON(&req); err != nil {
			jsonObj(c, nil, err)
			return
		}
		jsonObj(c, nil, database.GetDB().WithContext(c).Delete(&model.ClientPreset{}, req.ID).Error)
	})
}
