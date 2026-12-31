package models

import (
	"time"

	"github.com/google/uuid"
)

type WeddingEventStatus string

const (
	EventUpcoming  WeddingEventStatus = "upcoming"
	EventOngoing   WeddingEventStatus = "ongoing"
	EventCompleted WeddingEventStatus = "completed"
)

type WeddingEvent struct {
	ID        uuid.UUID          `gorm:"type:uuid;primary_key;default:gen_random_uuid()"`
	WeddingID uuid.UUID          `gorm:"type:uuid;not null;index"`
	Title     string             `gorm:"type:varchar(200);not null"`
	StartTime string             `gorm:"type:varchar(50);not null"`
	EndTime   string             `gorm:"type:varchar(50);not null"`
	Location  string             `gorm:"type:varchar(255);not null;default:''"`
	Status    WeddingEventStatus `gorm:"type:varchar(20);not null;default:'upcoming'"`
	SortOrder int                `gorm:"not null;default:0"`

	CreatedAt time.Time
	UpdatedAt time.Time

	Wedding Wedding `gorm:"foreignKey:WeddingID;constraint:OnDelete:CASCADE"`
}
