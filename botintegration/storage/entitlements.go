package storage

import "gorm.io/gorm"

func initializeEntitlements(tx *gorm.DB) error {
	statements := []string{
		`CREATE TRIGGER IF NOT EXISTS bot_operation_no_replace BEFORE INSERT ON bot_entitlement_operations
		 WHEN EXISTS (SELECT 1 FROM bot_entitlement_operations WHERE integration_id=NEW.integration_id
		   AND (operation_id=NEW.operation_id OR (NEW.order_ref IS NOT NULL AND order_ref=NEW.order_ref)))
		 BEGIN SELECT RAISE(ABORT,'business command replacement is forbidden'); END`,
		`CREATE TRIGGER IF NOT EXISTS bot_attempt_no_replace BEFORE INSERT ON bot_entitlement_attempts
		 WHEN EXISTS (SELECT 1 FROM bot_entitlement_attempts WHERE integration_id=NEW.integration_id AND attempt_id=NEW.attempt_id)
		 BEGIN SELECT RAISE(ABORT,'execution attempt replacement is forbidden'); END`,
		`CREATE TRIGGER IF NOT EXISTS bot_effect_no_replace BEFORE INSERT ON bot_entitlement_effects
		 WHEN EXISTS (SELECT 1 FROM bot_entitlement_effects WHERE integration_id=NEW.integration_id AND operation_id=NEW.operation_id)
		 BEGIN SELECT RAISE(ABORT,'committed effect replacement is forbidden'); END`,
		`CREATE TRIGGER IF NOT EXISTS bot_access_work_keep BEFORE DELETE ON bot_access_works
		 BEGIN SELECT RAISE(ABORT,'propagation generation history is immutable'); END`,
		`CREATE TRIGGER IF NOT EXISTS bot_access_work_fence BEFORE UPDATE ON bot_access_works
		 WHEN NEW.subscription_id IS NOT OLD.subscription_id OR NEW.requested<OLD.requested
		   OR NEW.requested>OLD.requested+1 OR NEW.completed<OLD.completed
		 BEGIN SELECT RAISE(ABORT,'propagation generation cannot rewind'); END`,
		`CREATE TRIGGER IF NOT EXISTS bot_access_work_no_replace BEFORE INSERT ON bot_access_works
		 WHEN EXISTS (SELECT 1 FROM bot_access_works WHERE subscription_id=NEW.subscription_id)
		 BEGIN SELECT RAISE(ABORT,'propagation generation replacement is forbidden'); END`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_bot_single_committed_attempt ON bot_entitlement_attempts
		 (integration_id,operation_id) WHERE state='committed'`,
		`CREATE TRIGGER IF NOT EXISTS bot_operation_no_update BEFORE UPDATE ON bot_entitlement_operations
		 BEGIN SELECT RAISE(ABORT,'business command is immutable'); END`,
		`CREATE TRIGGER IF NOT EXISTS bot_operation_no_delete BEFORE DELETE ON bot_entitlement_operations
		 BEGIN SELECT RAISE(ABORT,'business command history is immutable'); END`,
		`CREATE TRIGGER IF NOT EXISTS bot_attempt_no_update BEFORE UPDATE ON bot_entitlement_attempts
		 BEGIN SELECT RAISE(ABORT,'execution attempt is immutable'); END`,
		`CREATE TRIGGER IF NOT EXISTS bot_attempt_no_delete BEFORE DELETE ON bot_entitlement_attempts
		 BEGIN SELECT RAISE(ABORT,'execution history is immutable'); END`,
		`CREATE TRIGGER IF NOT EXISTS bot_effect_no_update BEFORE UPDATE ON bot_entitlement_effects
		 BEGIN SELECT RAISE(ABORT,'committed effect is immutable'); END`,
		`CREATE TRIGGER IF NOT EXISTS bot_effect_no_delete BEFORE DELETE ON bot_entitlement_effects
		 BEGIN SELECT RAISE(ABORT,'committed effect history is immutable'); END`,
		`CREATE TRIGGER IF NOT EXISTS bot_attempt_source BEFORE INSERT ON bot_entitlement_attempts
		 WHEN NOT EXISTS (SELECT 1 FROM bot_entitlement_operations o
		   WHERE o.integration_id=NEW.integration_id AND o.operation_id=NEW.operation_id)
		 OR NEW.sequence != 1+COALESCE((SELECT MAX(sequence) FROM bot_entitlement_attempts
		   WHERE integration_id=NEW.integration_id AND operation_id=NEW.operation_id),0)
		 OR EXISTS (SELECT 1 FROM bot_entitlement_attempts WHERE integration_id=NEW.integration_id AND operation_id=NEW.operation_id AND state='committed')
		 BEGIN SELECT RAISE(ABORT,'execution attempt requires its command and next sequence'); END`,
		`CREATE TRIGGER IF NOT EXISTS bot_effect_source BEFORE INSERT ON bot_entitlement_effects
		 WHEN NOT EXISTS (
		   SELECT 1 FROM bot_entitlement_attempts a JOIN bot_entitlement_operations o
		    ON o.integration_id=a.integration_id AND o.operation_id=a.operation_id
		   JOIN bot_access_works w ON w.subscription_id=o.subscription_id
		   WHERE a.integration_id=NEW.integration_id AND a.operation_id=NEW.operation_id
		    AND a.attempt_id=NEW.attempt_id AND a.state='committed'
		    AND w.requested>=NEW.work_generation AND NEW.created_at=a.created_at
		 ) BEGIN SELECT RAISE(ABORT,'committed effect requires its execution and durable work'); END`,
		`CREATE TRIGGER IF NOT EXISTS bot_control_source BEFORE INSERT ON bot_access_controls
		 WHEN NOT EXISTS (SELECT 1 FROM bot_subscription_bindings WHERE id=NEW.subscription_id)
		 BEGIN SELECT RAISE(ABORT,'access review requires a binding'); END`,
		`CREATE TRIGGER IF NOT EXISTS bot_control_no_replace BEFORE INSERT ON bot_access_controls
		 WHEN EXISTS (SELECT 1 FROM bot_access_controls WHERE subscription_id=NEW.subscription_id)
		 BEGIN SELECT RAISE(ABORT,'access review replacement is forbidden'); END`,
		`CREATE TRIGGER IF NOT EXISTS bot_control_identity BEFORE UPDATE ON bot_access_controls
		 WHEN NEW.subscription_id IS NOT OLD.subscription_id OR (OLD.known=1 AND NEW.known=0)
		 BEGIN SELECT RAISE(ABORT,'access review identity is immutable'); END`,
		`CREATE TRIGGER IF NOT EXISTS bot_control_keep BEFORE DELETE ON bot_access_controls
		 BEGIN SELECT RAISE(ABORT,'access review cannot be silently forgotten'); END`,
		`CREATE TRIGGER IF NOT EXISTS bot_control_revision_insert AFTER INSERT ON bot_access_controls
		 WHEN NEW.known=1 OR NEW.activation_due=1
		 BEGIN UPDATE bot_client_revisions SET revision=revision+1 WHERE subscription_id=NEW.subscription_id; END`,
		`CREATE TRIGGER IF NOT EXISTS bot_control_revision_update AFTER UPDATE ON bot_access_controls
		 WHEN NEW.known IS NOT OLD.known OR NEW.blocked IS NOT OLD.blocked
		   OR NEW.blocked_until IS NOT OLD.blocked_until OR NEW.activation_due IS NOT OLD.activation_due
		 BEGIN UPDATE bot_client_revisions SET revision=revision+1 WHERE subscription_id=NEW.subscription_id; END`,
		`CREATE TRIGGER IF NOT EXISTS bot_control_enforce AFTER UPDATE OF enable ON clients
		 WHEN NEW.enable=1 AND EXISTS (
		   SELECT 1 FROM bot_subscription_bindings b LEFT JOIN bot_access_controls p ON p.subscription_id=b.id
		   WHERE b.client_id=NEW.id AND (
		     (p.known=1 AND p.blocked=1 AND (p.blocked_until IS NULL OR p.blocked_until>unixepoch()))
		     OR (OLD.enable=0 AND p.subscription_id IS NOT NULL AND p.known=0)
		   )
		 ) BEGIN
		   SELECT CASE WHEN NEW.node_generation>=9223372036854775807
		     THEN RAISE(ABORT,'native access generation exhausted') END;
		   UPDATE clients SET enable=0,node_generation=node_generation+1 WHERE id=NEW.id;
		 END`,
	}
	for _, statement := range statements {
		if err := tx.Exec(statement).Error; err != nil {
			return err
		}
	}
	return nil
}
