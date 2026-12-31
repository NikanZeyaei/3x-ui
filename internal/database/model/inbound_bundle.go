package model

// InboundBundle is a reusable set of grants. IDs keep renames independent of assignments.
type InboundBundle struct {
	ID         int    `gorm:"primaryKey;autoIncrement" json:"id"`
	Name       string `gorm:"uniqueIndex;not null" json:"name"`
	Revision   string `gorm:"not null" json:"revision"`
	Paused     bool   `json:"paused"`
	ClientIDs  []int  `gorm:"serializer:json" json:"clientIds"`
	InboundIDs []int  `gorm:"serializer:json" json:"inboundIds"`
}
