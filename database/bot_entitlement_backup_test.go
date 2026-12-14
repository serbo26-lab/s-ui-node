package database

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/alireza0/s-ui/database/model"
)

func backupCommandJSON(t *testing.T, value any) (string, string) {
	t.Helper()
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(encoded)
	return string(encoded), hex.EncodeToString(digest[:])
}

func seedBotCommandHistory(t *testing.T) {
	t.Helper()
	command := map[string]any{"contract_version": "1", "panel_id": "panel-example", "operation_id": "operation-example",
		"customer_ref": "customer-example", "subscription_id": "subscription-example", "access_profile_id": "profile-example",
		"kind": "access_control", "access_control": map[string]any{"blocked": false, "blocked_until": nil, "reason": "", "restore_enabled": false}}
	request := map[string]any{"command": command, "execution": map[string]any{"attempt_id": "attempt-example", "expected_revision": 1, "profile_revision": nil}}
	before := map[string]any{"revision": 1, "enabled": true, "expiry": 0, "volume": 0, "auto_reset": false, "reset_days": 0, "next_reset": 0, "control_known": false, "restricted": false, "activation_due": false}
	after := map[string]any{}
	for key, value := range before {
		after[key] = value
	}
	after["revision"], after["control_known"] = 2, true
	commandJSON, commandHash := backupCommandJSON(t, command)
	requestJSON, requestHash := backupCommandJSON(t, request)
	effectJSON, effectHash := backupCommandJSON(t, map[string]any{"before": before, "after": after, "committed_at": "1970-01-01T00:00:01Z", "traffic_action": "preserve"})
	beforeRevision, afterRevision := int64(1), int64(2)
	for _, row := range []any{
		&model.BotCredentialCommand{CredentialID: "synthetic-digest", Command: "access_control"},
		&model.BotAccessControl{SubscriptionID: "subscription-example", Known: true, UpdatedAt: 1},
		&model.BotEntitlementOperation{IntegrationID: "integration-example", OperationID: "operation-example", CustomerRef: "customer-example", SubscriptionID: "subscription-example", Kind: "access_control", CommandJSON: commandJSON, CommandHash: commandHash, CreatedAt: 1},
		&model.BotEntitlementAttempt{IntegrationID: "integration-example", OperationID: "operation-example", AttemptID: "attempt-example", Sequence: 1, RequestJSON: requestJSON, RequestHash: requestHash, State: "committed", BeforeRevision: &beforeRevision, AfterRevision: &afterRevision, CreatedAt: 1},
		&model.BotAccessWork{SubscriptionID: "subscription-example", Requested: 1, InboundsJSON: "[]"},
		&model.BotEntitlementEffect{IntegrationID: "integration-example", OperationID: "operation-example", AttemptID: "attempt-example", EffectJSON: effectJSON, EffectHash: effectHash, WorkGeneration: 1, CreatedAt: 1},
	} {
		if err := db.Create(row).Error; err != nil {
			t.Fatalf("seeding command history %T: %v", row, err)
		}
	}
}

func TestNativeBackupRetainsEntitlementJournalAndPendingDelivery(t *testing.T) {
	if err := InitDB(filepath.Join(t.TempDir(), "native.db")); err != nil {
		t.Fatal(err)
	}
	seedEveryTable(t)
	contents, err := GetDb("")
	if err != nil {
		t.Fatal(err)
	}
	restored := openBackup(t, contents)
	for _, table := range botEntitlementSchema() {
		var count int64
		if err := restored.Table(table.name).Count(&count).Error; err != nil || count != 1 {
			t.Fatal("native backup lost an entitlement table")
		}
	}
	for _, query := range []string{
		`UPDATE bot_entitlement_operations SET command_hash='changed'`,
		`DELETE FROM bot_entitlement_attempts`,
		`UPDATE bot_entitlement_effects SET work_generation=2`,
		`UPDATE bot_access_works SET requested=0`,
		`DELETE FROM bot_access_controls`,
	} {
		if err := restored.Exec(query).Error; err == nil {
			t.Fatal("native restore dropped command integrity guards")
		}
	}
}

func TestNativeBackupRejectsIndependentEntitlementHistoryExclusions(t *testing.T) {
	if err := InitDB(filepath.Join(t.TempDir(), "native.db")); err != nil {
		t.Fatal(err)
	}
	seedEveryTable(t)
	for _, table := range []string{"bot_entitlement_operations", "bot_entitlement_attempts", "bot_entitlement_effects", "bot_access_works", "bot_access_controls"} {
		if _, err := GetDb(table); err == nil {
			t.Fatal("partial entitlement exclusion silently produced an unsafe restore")
		}
	}
}
