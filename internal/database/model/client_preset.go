package model

// ClientPreset deliberately stores a policy rather than a client. No user
// identifier, subscription, keys, comments or usage belong in this table.
type ClientPreset struct {
	ID     int                `json:"id" gorm:"primaryKey"`
	Name   string             `json:"name" gorm:"uniqueIndex;not null"`
	Policy ClientPresetPolicy `json:"policy" gorm:"serializer:json;type:text;not null"`
}

type ClientPresetPolicy struct {
	InboundIDs      []int   `json:"inboundIds"`
	Group           string  `json:"group"`
	Flow            string  `json:"flow"`
	TotalGB         float64 `json:"totalGB"`
	LimitIP         int     `json:"limitIp"`
	LimitHWID       int     `json:"limitHwid"`
	Reset           int     `json:"reset"`
	ResetDay        int     `json:"resetDay"`
	ResetWeekday    int     `json:"resetWeekday"`
	ResetMax        int     `json:"resetMax"`
	TrafficReset    string  `json:"trafficReset"`
	TrafficResetDay int     `json:"trafficResetDay"`
	Start           string  `json:"start"`
	Days            float64 `json:"days"`
	Cutoff          int64   `json:"cutoff"`
	Prefix          string  `json:"prefix"`
	Suffix          string  `json:"suffix"`
}
