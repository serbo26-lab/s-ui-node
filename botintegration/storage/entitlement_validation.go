package storage

import (
	"errors"

	"gorm.io/gorm"
)

// ValidateEntitlements is also used after a native restore. Omitting only one
// side of a command, its access review or delivery history must fail closed.
func ValidateEntitlements(tx *gorm.DB) error {
	var invalid int64
	err := tx.Raw(`SELECT COUNT(*) FROM (
	 SELECT g.credential_id FROM bot_credential_commands g LEFT JOIN bot_credentials c ON c.digest=g.credential_id WHERE c.digest IS NULL
	 UNION ALL SELECT p.subscription_id FROM bot_access_controls p LEFT JOIN bot_subscription_bindings b ON b.id=p.subscription_id WHERE b.id IS NULL
	 UNION ALL SELECT o.operation_id FROM bot_entitlement_operations o LEFT JOIN bot_subscription_bindings b ON b.id=o.subscription_id
	   WHERE b.id IS NULL OR b.integration_id!=o.integration_id OR b.customer_ref!=o.customer_ref
	    OR NOT EXISTS(SELECT 1 FROM bot_entitlement_attempts a WHERE a.integration_id=o.integration_id AND a.operation_id=o.operation_id)
	 UNION ALL SELECT a.attempt_id FROM bot_entitlement_attempts a LEFT JOIN bot_entitlement_operations o ON o.integration_id=a.integration_id AND o.operation_id=a.operation_id
	   WHERE o.operation_id IS NULL OR a.created_at<o.created_at
	    OR a.sequence!=(SELECT COUNT(*) FROM bot_entitlement_attempts p WHERE p.integration_id=a.integration_id AND p.operation_id=a.operation_id AND p.sequence<=a.sequence)
	    OR (a.state='committed' AND NOT EXISTS(SELECT 1 FROM bot_entitlement_effects e WHERE e.integration_id=a.integration_id AND e.operation_id=a.operation_id AND e.attempt_id=a.attempt_id))
	 UNION ALL SELECT e.operation_id FROM bot_entitlement_effects e
	   LEFT JOIN bot_entitlement_attempts a ON a.integration_id=e.integration_id AND a.operation_id=e.operation_id AND a.attempt_id=e.attempt_id
	   LEFT JOIN bot_entitlement_operations o ON o.integration_id=e.integration_id AND o.operation_id=e.operation_id
	   LEFT JOIN bot_access_works w ON w.subscription_id=o.subscription_id
	   WHERE a.attempt_id IS NULL OR a.state!='committed' OR a.created_at!=e.created_at OR w.subscription_id IS NULL OR w.requested<e.work_generation
	 UNION ALL SELECT w.subscription_id FROM bot_access_works w LEFT JOIN bot_subscription_bindings b ON b.id=w.subscription_id
	   LEFT JOIN bot_access_controls p ON p.subscription_id=w.subscription_id WHERE b.id IS NULL OR p.subscription_id IS NULL
	)`).Scan(&invalid).Error
	if err != nil {
		return err
	}
	if invalid != 0 {
		return errors.New("entitlement decision or delivery history is incomplete")
	}
	return nil
}
