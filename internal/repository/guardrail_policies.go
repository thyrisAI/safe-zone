package repository

import (
	"context"

	"gorm.io/gorm/clause"
	"thyris-sz/internal/database"
	"thyris-sz/internal/models"
)

func ListGuardrailPolicies(ctx context.Context) ([]models.GuardrailPolicy, error) {
	var policies []models.GuardrailPolicy
	err := database.DB.WithContext(ctx).Select("name", "revision", "enabled").Order("name").Find(&policies).Error
	return policies, err
}

func GetGuardrailPolicy(ctx context.Context, name string) (models.GuardrailPolicy, error) {
	var policy models.GuardrailPolicy
	err := database.DB.WithContext(ctx).First(&policy, "name = ?", name).Error
	return policy, err
}

// SaveGuardrailPolicy replaces the full rule set only at the expected revision.
// Revision zero creates a new policy and cannot overwrite an existing one.
func SaveGuardrailPolicy(ctx context.Context, expectedRevision int64, policy models.GuardrailPolicy) (bool, error) {
	db := database.DB.WithContext(ctx)
	if expectedRevision == 0 {
		result := db.Clauses(clause.OnConflict{DoNothing: true}).Create(&policy)
		return result.RowsAffected == 1, result.Error
	}
	result := db.Model(&models.GuardrailPolicy{}).
		Where("name = ? AND revision = ?", policy.Name, expectedRevision).
		Updates(map[string]any{"enabled": policy.Enabled, "rules_json": policy.RulesJSON, "revision": policy.Revision})
	return result.RowsAffected == 1, result.Error
}
