package models

import (
	"time"

	"github.com/google/uuid"
)

type Wedding struct {
	ID           uuid.UUID  `gorm:"type:uuid;primary_key;default:gen_random_uuid()"`
	OwnerID      uuid.UUID  `gorm:"type:uuid;not null;index"`
	CoupleLinkID *uuid.UUID `gorm:"type:uuid;index"`
	Title        string     `gorm:"type:varchar(150);not null"`
	BrideName    string     `gorm:"type:varchar(120);not null"`
	GroomName    string     `gorm:"type:varchar(120);not null"`
	WeddingDate  *time.Time `gorm:"type:date"`
	VenueName    string     `gorm:"type:varchar(255);not null;default:''"`
	Slug         string     `gorm:"type:varchar(100);uniqueIndex;not null"`
	TotalBudget  int64      `gorm:"not null;default:0"`

	CreatedAt time.Time
	UpdatedAt time.Time

	Owner      User        `gorm:"foreignKey:OwnerID"`
	CoupleLink *CoupleLink `gorm:"foreignKey:CoupleLinkID"`
}
