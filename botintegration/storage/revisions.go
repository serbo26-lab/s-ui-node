package storage

import (
	"errors"

	"gorm.io/gorm"
)

// BackfillRevisions is allowed only when the revision table is first introduced.
// A later missing row must not reset a previously issued concurrency fence to 1.
func BackfillRevisions(tx *gorm.DB) error {
	return tx.Exec(`INSERT INTO bot_client_revisions(subscription_id, revision)
	  SELECT id, 1 FROM bot_subscription_bindings`).Error
}

func ValidateRevisions(tx *gorm.DB) error {
	var invalid int64
	err := tx.Raw(`SELECT COUNT(*) FROM (
	  SELECT b.id FROM bot_subscription_bindings b
	  LEFT JOIN bot_client_revisions r ON r.subscription_id=b.id
	  LEFT JOIN clients c ON c.id=b.client_id
	  WHERE r.subscription_id IS NULL OR r.revision < 1 OR typeof(r.revision)!='integer'
	    OR (b.client_id IS NOT NULL AND c.id IS NULL)
	  UNION ALL SELECT r.subscription_id FROM bot_client_revisions r
	  LEFT JOIN bot_subscription_bindings b ON b.id=r.subscription_id WHERE b.id IS NULL
	)`).Scan(&invalid).Error
	if err != nil {
		return err
	}
	if invalid != 0 {
		return errors.New("subscription revision history is incomplete")
	}
	return ValidateEntitlements(tx)
}

func initializeRevisions(tx *gorm.DB) error {
	statements := []string{
		`CREATE INDEX IF NOT EXISTS idx_bot_owner_page ON bot_subscription_bindings
		  (integration_id,customer_ref,created_at DESC,id COLLATE BINARY)`,
		`CREATE TRIGGER IF NOT EXISTS bot_revision_insert BEFORE INSERT ON bot_client_revisions
		WHEN NEW.revision != 1 OR NOT EXISTS (SELECT 1 FROM bot_subscription_bindings WHERE id=NEW.subscription_id)
		BEGIN SELECT RAISE(ABORT, 'revision enrollment requires a binding'); END`,
		`CREATE TRIGGER IF NOT EXISTS bot_revision_identity BEFORE UPDATE ON bot_client_revisions
		WHEN NEW.subscription_id IS NOT OLD.subscription_id OR NEW.revision != OLD.revision+1
		  OR typeof(NEW.revision)!='integer'
		BEGIN SELECT RAISE(ABORT, 'revision must advance exactly once'); END`,
		`CREATE TRIGGER IF NOT EXISTS bot_revision_keep BEFORE DELETE ON bot_client_revisions
		BEGIN SELECT RAISE(ABORT, 'revision history is immutable'); END`,
		`CREATE TRIGGER IF NOT EXISTS bot_revision_no_replace BEFORE INSERT ON bot_client_revisions
		WHEN EXISTS (SELECT 1 FROM bot_client_revisions WHERE subscription_id=NEW.subscription_id)
		BEGIN SELECT RAISE(ABORT, 'revision replacement is forbidden'); END`,
		`CREATE TRIGGER IF NOT EXISTS bot_binding_revision AFTER INSERT ON bot_subscription_bindings
		BEGIN INSERT INTO bot_client_revisions(subscription_id,revision) VALUES(NEW.id,1); END`,
		`CREATE TRIGGER IF NOT EXISTS bot_binding_revision_change AFTER UPDATE ON bot_subscription_bindings
		WHEN NEW.label IS NOT OLD.label OR NEW.revoked_at IS NOT OLD.revoked_at OR NEW.retired_at IS NOT OLD.retired_at
		BEGIN
		  SELECT CASE WHEN NOT EXISTS (SELECT 1 FROM bot_client_revisions WHERE subscription_id=NEW.id)
		    THEN RAISE(ABORT, 'subscription revision is missing') END;
		  UPDATE bot_client_revisions SET revision=revision+1 WHERE subscription_id=NEW.id;
		END`,
		`CREATE TRIGGER IF NOT EXISTS bot_client_revision_change AFTER UPDATE ON clients
		WHEN NEW.enable IS NOT OLD.enable OR NEW.expiry IS NOT OLD.expiry OR NEW.volume IS NOT OLD.volume
		  OR NEW.auto_reset IS NOT OLD.auto_reset OR NEW.reset_days IS NOT OLD.reset_days
		  OR NEW.next_reset IS NOT OLD.next_reset OR NEW.delay_start IS NOT OLD.delay_start
		  OR NEW."group" IS NOT OLD."group" OR NEW.inbounds IS NOT OLD.inbounds
		  OR NEW.config IS NOT OLD.config OR NEW.links IS NOT OLD.links OR NEW.name IS NOT OLD.name
		  OR NEW.node_generation IS NOT OLD.node_generation OR NEW.created_at IS NOT OLD.created_at
		BEGIN
		  SELECT CASE WHEN EXISTS (
		    SELECT 1 FROM bot_subscription_bindings b LEFT JOIN bot_client_revisions r ON r.subscription_id=b.id
		    WHERE b.client_id=NEW.id AND r.subscription_id IS NULL
		  ) THEN RAISE(ABORT, 'subscription revision is missing') END;
		  UPDATE bot_client_revisions SET revision=revision+1 WHERE subscription_id IN (
		    SELECT id FROM bot_subscription_bindings WHERE client_id=NEW.id
		  );
		END`,
	}
	for _, statement := range statements {
		if err := tx.Exec(statement).Error; err != nil {
			return err
		}
	}
	return nil
}
