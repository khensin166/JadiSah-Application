package models

import (
	"gorm.io/gorm"
)

func Migrate(db *gorm.DB) error {
	return db.AutoMigrate(
		&User{},
		&Role{},
		&Permission{},
		&CoupleLink{},
		&Wedding{},
		&WeddingEvent{},
		&ChecklistTask{},
		&LimenSession{},
		&LimenVerification{},
		&LimenAccount{},
	)
}
