package database

import (
	"github.com/alireza0/s-ui/botintegration/storage"
	"github.com/alireza0/s-ui/database/model"
	"gorm.io/gorm"
)

func botIntegrationSchema() []table {
	return []table{
		{"bot_panel_identities", &model.BotPanelIdentity{}, copyRows[model.BotPanelIdentity]},
		{"bot_integrations", &model.BotIntegration{}, copyRows[model.BotIntegration]},
		{"bot_credentials", &model.BotCredential{}, copyRows[model.BotCredential]},
		{"bot_group_profiles", &model.BotGroupProfile{}, copyRows[model.BotGroupProfile]},
		{"bot_integration_groups", &model.BotIntegrationGroup{}, copyRows[model.BotIntegrationGroup]},
		{"bot_subscription_bindings", &model.BotSubscriptionBinding{}, copyRows[model.BotSubscriptionBinding]},
		{"bot_client_revisions", &model.BotClientRevision{}, copyRows[model.BotClientRevision]},
	}
}

func initializeBotIntegrationSchema(tx *gorm.DB, introduceRevisions bool) error {
	if err := storage.Initialize(tx); err != nil {
		return err
	}
	if introduceRevisions {
		if err := storage.BackfillRevisions(tx); err != nil {
			return err
		}
	}
	return storage.ValidateRevisions(tx)
}
