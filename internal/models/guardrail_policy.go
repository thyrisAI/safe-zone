package models

// GuardrailPolicy stores an atomically replaceable configuration snapshot.
type GuardrailPolicy struct {
	Name      string `gorm:"size:63;primaryKey"`
	Revision  int64  `gorm:"not null"`
	Enabled   bool   `gorm:"not null"`
	RulesJSON string `gorm:"type:jsonb;not null"`
}
