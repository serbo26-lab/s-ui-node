package database

import "github.com/alireza0/s-ui/database/model"

func botEntitlementSchema() []table {
	return []table{
		{"bot_credential_commands", &model.BotCredentialCommand{}, copyRows[model.BotCredentialCommand]},
		{"bot_access_controls", &model.BotAccessControl{}, copyRows[model.BotAccessControl]},
		{"bot_entitlement_operations", &model.BotEntitlementOperation{}, copyRows[model.BotEntitlementOperation]},
		{"bot_entitlement_attempts", &model.BotEntitlementAttempt{}, copyRows[model.BotEntitlementAttempt]},
		{"bot_access_works", &model.BotAccessWork{}, copyRows[model.BotAccessWork]},
		{"bot_entitlement_effects", &model.BotEntitlementEffect{}, copyRows[model.BotEntitlementEffect]},
	}
}
