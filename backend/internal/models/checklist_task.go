package models

import (
	"time"

	"github.com/google/uuid"
)

type ChecklistTask struct {
	ID          uuid.UUID `gorm:"type:uuid;primary_key;default:gen_random_uuid()"`
	WeddingID   uuid.UUID `gorm:"type:uuid;not null;index"`
	Title       string    `gorm:"type:varchar(255);not null"`
	Category    string    `gorm:"type:varchar(100);not null;default:'Umum'"`
	DueDate     string    `gorm:"type:varchar(50);not null;default:''"`
	IsCompleted bool      `gorm:"not null;default:false"`

	CreatedAt time.Time
	UpdatedAt time.Time

	Wedding Wedding `gorm:"foreignKey:WeddingID;constraint:OnDelete:CASCADE"`
}
