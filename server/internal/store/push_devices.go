package store

import (
	"context"
	"encoding/json"

	"gorm.io/gorm"

	"github.com/touwaeriol/agent-teams/server/internal/credvault"
)

// SealedPushDevice is a push device's sealed address with what its AAD names (reseal).
type SealedPushDevice struct {
	ID, UserID, Platform, TokenHash string
	Sealed                          credvault.Sealed `gorm:"serializer:json"`
}

// SealedPushDevices lists every push device's sealed address (atctl admin reseal).
func (s *Store) SealedPushDevices(ctx context.Context) ([]SealedPushDevice, error) {
	var out []SealedPushDevice
	err := s.g(ctx).Table("at_push_devices").Select("id, user_id, platform, token_hash, sealed").Order("id").Find(&out).Error
	return out, err
}

// ResealPushDevice replaces a device's sealed address (reseal re-wraps its DEK).
func (s *Store) ResealPushDevice(ctx context.Context, id string, sealed credvault.Sealed) error {
	raw, err := json.Marshal(sealed)
	if err != nil {
		return err
	}
	return Changed(s.g(ctx).Table("at_push_devices").Where("id = ?", id).Update("sealed", gorm.Expr("?::jsonb", string(raw))))
}
