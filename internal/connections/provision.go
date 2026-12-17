package connections

import (
	"context"
	"fmt"

	"github.com/db-manager/db-manager/internal/storage"
)

// ProvisionFromFile adds read-only startup profiles owned by the deployment.
// The name identifies an existing profile, whose saved settings always take precedence.
func (s *Service) ProvisionFromFile(ctx context.Context, filePath string) error {
	entries, err := readProvisionedProfiles(filePath)
	if err != nil {
		return err
	}
	existing, err := s.repo.ListConnectionProfiles(ctx)
	if err != nil {
		return err
	}
	names := make(map[string]struct{}, len(existing))
	for _, profile := range existing {
		names[profile.Name] = struct{}{}
	}

	profiles := make([]storage.ConnectionProfile, 0, len(entries))
	for i, entry := range entries {
		if _, exists := names[entry.input.Name]; exists {
			continue
		}
		input := entry.input
		input.Password, err = readProvisionedPassword(entry.passwordFile)
		if err != nil {
			return fmt.Errorf("connection profile %d: %w", i+1, err)
		}
		input.IsProduction = s.requireVerifiedTLS
		profile, err := s.prepareProfile(ctx, "", input)
		if err != nil {
			return fmt.Errorf("connection profile %d: %w", i+1, err)
		}
		profiles = append(profiles, profile)
	}
	return s.repo.CreateMissingConnectionProfiles(ctx, profiles)
}
