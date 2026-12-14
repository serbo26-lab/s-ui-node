// Package storage installs native integrity guards for integration records.
package storage

import "gorm.io/gorm"

// Initialize is idempotent and enrolls no customer. Backups install the guards
// after copying historical rows, which may refer to a now-revoked grant.
func Initialize(tx *gorm.DB) error {
	statements := []string{
		`CREATE TRIGGER IF NOT EXISTS bot_binding_insert BEFORE INSERT ON bot_subscription_bindings
		WHEN NEW.client_id IS NOT NULL AND (
		  NEW.revoked_at IS NOT NULL OR NOT EXISTS (
		    SELECT 1 FROM clients c
		    JOIN bot_group_profiles p ON p.name = c."group"
		    JOIN bot_integration_groups g ON g.profile_id = p.id
		    JOIN bot_integrations i ON i.id = g.integration_id
		    WHERE c.id = NEW.client_id AND p.id = NEW.profile_id
		      AND i.id = NEW.integration_id AND i.enabled = 1
		      AND (i.expires_at = 0 OR i.expires_at > NEW.created_at)
		  )
		) BEGIN SELECT RAISE(ABORT, 'binding enrollment conflict'); END`,
		`CREATE TRIGGER IF NOT EXISTS bot_binding_identity BEFORE UPDATE ON bot_subscription_bindings
		WHEN NEW.id IS NOT OLD.id OR NEW.integration_id IS NOT OLD.integration_id
		  OR NEW.customer_ref IS NOT OLD.customer_ref OR NEW.profile_id IS NOT OLD.profile_id
		  OR NEW.kind IS NOT OLD.kind OR NEW.created_at IS NOT OLD.created_at
		  OR (NEW.client_id IS NOT OLD.client_id AND NOT (
		    OLD.client_id IS NOT NULL AND NEW.client_id IS NULL
		    AND NEW.retired_at IS NOT NULL AND NOT EXISTS (SELECT 1 FROM clients WHERE id = OLD.client_id)
		  ))
		  OR (OLD.retired_at IS NOT NULL AND NEW.retired_at IS NOT OLD.retired_at)
		  OR (OLD.client_id IS NOT NULL AND NEW.client_id IS NOT NULL AND NEW.retired_at IS NOT OLD.retired_at)
		  OR (OLD.revoked_at IS NOT NULL AND NEW.revoked_at IS NOT OLD.revoked_at)
		  OR (NEW.revoked_at IS NOT NULL AND NEW.revoked_at < NEW.created_at)
		BEGIN SELECT RAISE(ABORT, 'binding identity is immutable'); END`,
		`CREATE TRIGGER IF NOT EXISTS bot_binding_keep_history BEFORE DELETE ON bot_subscription_bindings
		BEGIN SELECT RAISE(ABORT, 'binding history is immutable'); END`,
		`CREATE TRIGGER IF NOT EXISTS bot_binding_retire_client AFTER DELETE ON clients
		BEGIN UPDATE bot_subscription_bindings SET client_id = NULL,
		  retired_at = MAX(unixepoch(), created_at) WHERE client_id = OLD.id; END`,
		`CREATE TRIGGER IF NOT EXISTS bot_binding_client_id BEFORE UPDATE OF id ON clients
		WHEN NEW.id IS NOT OLD.id AND EXISTS (SELECT 1 FROM bot_subscription_bindings WHERE client_id = OLD.id)
		BEGIN SELECT RAISE(ABORT, 'bound client identity is immutable'); END`,
		`CREATE TRIGGER IF NOT EXISTS bot_binding_no_replace BEFORE INSERT ON clients
		WHEN EXISTS (SELECT 1 FROM bot_subscription_bindings WHERE client_id = NEW.id)
		BEGIN SELECT RAISE(ABORT, 'bound client replacement is forbidden'); END`,
	}
	for _, statement := range statements {
		if err := tx.Exec(statement).Error; err != nil {
			return err
		}
	}
	if err := initializeRevisions(tx); err != nil {
		return err
	}
	return initializeEntitlements(tx)
}
