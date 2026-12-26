package model

// PersonalWGProfile belongs only to one client generation. This table is
// deliberately absent from Client and Links (including their JSON editors).
type PersonalWGProfile struct {
	ID            uint   `json:"-" gorm:"primaryKey;autoIncrement"`
	ClientID      uint   `json:"-" gorm:"not null;uniqueIndex:personal_wg_name"`
	ClientCreated int64  `json:"-" gorm:"not null;uniqueIndex:personal_wg_name"`
	Name          string `json:"-" gorm:"not null;uniqueIndex:personal_wg_name"`
	Revision      string `json:"-" gorm:"not null"`
	Sealed        []byte `json:"-" gorm:"not null"`
}

func (PersonalWGProfile) TableName() string { return "personal_wg_profiles" }
